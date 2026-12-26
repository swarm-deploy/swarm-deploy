package messagecontext

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/mock/gomock"
)

func TestMessageContextValidator(t *testing.T) {
	refs := []domain.MessageContext{
		domain.NewMessageContext(domain.ServiceContextParams{Stack: "private-stack", Service: "api"}),
		domain.NewMessageContext(domain.PageContextParams{Page: domain.ContextPageCluster}),
	}
	for _, tc := range []struct {
		name, verdict, reason string
		err                   error
		status                codes.Code
	}{
		{name: "accepted", verdict: "accepted"},
		{name: "rejected", verdict: "rejected", reason: "invalid_node_id",
			err: fmt.Errorf("wrapped: %w", &ValidationError{Code: "invalid_node_id", Message: "private-field-data"})},
		{name: "error", verdict: "error", reason: "message_context_validation_failed", status: codes.Error,
			err: errors.New("private-internal-data")},
		{name: "empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := tracetest.NewSpanRecorder()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()), sdktrace.WithSpanProcessor(recorder))
			t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.Background())) })
			tracer := provider.Tracer("test")
			deadline := time.Now().Add(time.Minute)
			deadlineCtx, cancel := context.WithDeadline(t.Context(), deadline)
			defer cancel()
			ctx, parent := tracer.Start(deadlineCtx, "assistant.Chat")
			defer parent.End()

			ctrl := gomock.NewController(t)
			first, second, third := NewMockRule(ctrl), NewMockRule(ctrl), NewMockRule(ctrl)
			validator := NewMessageContextValidator(tracer, first, second, third)
			check := func(ctx context.Context, _ []domain.MessageContext) {
				actual, ok := ctx.Deadline()
				assert.True(t, ok)
				assert.Equal(t, deadline, actual)
				assert.Equal(t, parent.SpanContext().TraceID(), trace.SpanContextFromContext(ctx).TraceID())
				assert.NotEqual(t, parent.SpanContext().SpanID(), trace.SpanContextFromContext(ctx).SpanID())
			}
			if tc.verdict == "" {
				require.NoError(t, validator.Validate(ctx, nil))
				assert.Empty(t, recorder.Ended())
				return
			}
			calls := []any{
				first.EXPECT().Validate(gomock.Any(), refs).Do(check).Return(nil),
				second.EXPECT().Validate(gomock.Any(), refs).Do(check).Return(tc.err),
			}
			if tc.err != nil {
				calls = append(calls, second.EXPECT().Name().Return("second"))
			} else {
				calls = append(calls, third.EXPECT().Validate(gomock.Any(), refs).Do(check).Return(nil))
			}
			gomock.InOrder(calls...)

			assert.ErrorIs(t, validator.Validate(ctx, refs), tc.err)
			ended := recorder.Ended()
			require.Len(t, ended, 1)
			span := ended[0]
			assert.Equal(t, "assistant.MessageContextValidator.Validate", span.Name())
			assert.Equal(t, parent.SpanContext(), span.Parent())
			assert.Equal(t, tc.status, span.Status().Code)
			want := []attribute.KeyValue{
				tracing.AssistantContextCount.Int(2), tracing.AssistantValidationResult.String(tc.verdict),
			}
			if tc.err != nil {
				want = append(want, tracing.AssistantValidationRule.String("second"),
					tracing.AssistantValidationReason.String(tc.reason))
			}
			assert.ElementsMatch(t, want, span.Attributes())
			if tc.status == codes.Error {
				require.Len(t, span.Events(), 1)
				assert.NotContains(t, fmt.Sprint(span.Events()[0].Attributes), "private")
				assert.Equal(t, tc.reason, span.Status().Description)
			} else {
				assert.Empty(t, span.Events())
			}
		})
	}
}

func TestDuplicatesRuleComparesTypedParameters(t *testing.T) {
	service := domain.NewMessageContext(domain.ServiceContextParams{Stack: "a", Service: "api"})
	deployment := domain.NewMessageContext(domain.DeploymentContextParams{
		DeploymentID: "550e8400-e29b-41d4-a716-446655440000", AttemptID: "550e8400-e29b-41d4-a716-446655440001",
	})
	unique := []domain.MessageContext{
		service,
		domain.NewMessageContext(domain.ServiceContextParams{Stack: "a", Service: "worker"}),
		domain.NewMessageContext(domain.ServiceContextParams{Stack: "b", Service: "api"}),
		deployment,
		domain.NewMessageContext(domain.DeploymentContextParams{
			DeploymentID: "550e8400-e29b-41d4-a716-446655440000", AttemptID: "550e8400-e29b-41d4-a716-446655440002",
		}),
	}
	require.NoError(t, (ReferencesRule{}).Validate(t.Context(), unique))
	require.NoError(t, (DuplicatesRule{}).Validate(t.Context(), unique))
	for _, ref := range []domain.MessageContext{service, deployment} {
		var rejected *ValidationError
		err := (DuplicatesRule{}).Validate(t.Context(), append(unique, ref))
		require.ErrorAs(t, err, &rejected)
		assert.Equal(t, "duplicate_context", rejected.Code)
		assert.Equal(t, "context[5]", rejected.Message)
	}
}

func TestCommitReference(t *testing.T) {
	for _, tc := range []struct {
		hash  string
		valid bool
	}{
		{"0123456789abcdef0123456789abcdef01234567", true},
		{"0123456789abcdef0123456789abcdef0123456g", false},
		{"HEAD", false}, {"", false},
	} {
		t.Run(tc.hash, func(t *testing.T) {
			ref := domain.NewMessageContext(domain.CommitContextParams{Commit: tc.hash})
			err := (ReferencesRule{}).Validate(t.Context(), []domain.MessageContext{ref})
			if tc.valid {
				require.NoError(t, err)
				return
			}
			var rejected *ValidationError
			require.ErrorAs(t, err, &rejected)
			assert.Equal(t, "invalid_commit", rejected.Code)
			assert.Equal(t, "context[0].params.commit", rejected.Message)
		})
	}
}
