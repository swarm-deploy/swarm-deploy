//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=$GOFILE -destination=mock_rule_test.go -package=messagecontext

package messagecontext

import (
	"context"
	"errors"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"go.opentelemetry.io/otel/trace"
)

// Rule validates the whole, read-only snapshot of references in request order.
type Rule interface {
	// Name returns a stable, low-cardinality name.
	Name() string
	// Validate checks the references and returns a ValidationError for a client rejection.
	Validate(ctx context.Context, contexts []domain.MessageContext) error
}

// ValidationError describes a safe rejection of a message's attachments.
type ValidationError struct {
	// Code identifies the reason. It must come from a fixed set of codes.
	Code string
	// Message is the safe field path for the HTTP error.
	Message string
}

// Error returns the safe field path.
func (e *ValidationError) Error() string { return e.Message }

// MessageContextValidator runs the configured rules in order and records their overall result.
type MessageContextValidator struct {
	tracer trace.Tracer
	rules  []Rule
}

// NewMessageContextValidator creates a validator with an ordered set of rules.
func NewMessageContextValidator(tracer trace.Tracer, rules ...Rule) *MessageContextValidator {
	return &MessageContextValidator{tracer: tracer, rules: rules}
}

var errValidationFailed = errors.New("message_context_validation_failed")

// Validate stops at the first rejection or internal failure.
func (v *MessageContextValidator) Validate(ctx context.Context, contexts []domain.MessageContext) error {
	if len(contexts) == 0 {
		return nil
	}

	ctx, span := v.tracer.Start(ctx, "assistant.MessageContextValidator.Validate",
		trace.WithAttributes(tracing.AssistantContextCount.Int(len(contexts))))
	defer span.End()
	for _, rule := range v.rules {
		err := rule.Validate(ctx, contexts)
		if err == nil {
			continue
		}
		span.SetAttributes(tracing.AssistantValidationRule.String(rule.Name()))
		var rejection *ValidationError
		if errors.As(err, &rejection) {
			span.SetAttributes(
				tracing.AssistantValidationResult.String("rejected"),
				tracing.AssistantValidationReason.String(rejection.Code),
			)
		} else {
			span.SetAttributes(
				tracing.AssistantValidationResult.String("error"),
				tracing.AssistantValidationReason.String(errValidationFailed.Error()),
			)
			tracing.FailSpan(span, errValidationFailed)
		}
		return err
	}

	span.SetAttributes(tracing.AssistantValidationResult.String("accepted"))
	return nil
}
