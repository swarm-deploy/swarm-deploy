package operations

import (
	"context"
	"errors"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
)

func isSelfHealOperation(op OperationType) bool {
	return op == OperationServiceSelfHealEnable || op == OperationServiceSelfHealDisable
}

func (t *Turn) collectSelfHeal(
	ctx context.Context, op PendingOperation, target string,
) (string, domain.TokenUsage) {
	var usage domain.TokenUsage
	if !t.OperationAllowed(op.Type) {
		t.pending.delete(t.conversationID)
		return t.texts.Text("operation.forbidden"), usage
	}
	if target == "" {
		t.next = &op
		return t.texts.Text("operation.ask_target"), usage
	}
	resolution, usage, err := t.serviceTargets.resolve(ctx, target)
	if err != nil {
		t.pending.delete(t.conversationID)
		return t.texts.Text("operation.catalog_failed"), usage
	}
	if !resolution.ok {
		t.next = &op
		t.selection = resolution.selection
		return resolution.message, usage
	}
	return t.prepareSelfHealOperation(ctx, op, resolution.stack, resolution.service), usage
}

func (t *Turn) prepareSelfHealOperation(
	ctx context.Context, op PendingOperation, stack, service string,
) string {
	desiredEnabled := op.Type == OperationServiceSelfHealEnable
	plan, err := t.prepareSelfHeal(ctx, stack, service, desiredEnabled)
	if err != nil {
		t.pending.delete(t.conversationID)
		if errors.Is(err, usecase.ErrServiceCatalogUnavailable) {
			return t.texts.Text("operation.catalog_failed")
		}
		return t.texts.Format("operation.failed", map[string]any{"Error": err.Error()})
	}
	if plan.Policy.Enabled == desiredEnabled {
		t.pending.delete(t.conversationID)
		message := "result.self_heal_enabled"
		if op.Type == OperationServiceSelfHealDisable {
			message = "result.self_heal_disabled"
		}
		return t.texts.Format(message, t.selfHealMessageData(plan))
	}
	op.SelfHealPlan = plan
	return t.confirmOperation(op)
}

func (f *Flow) selfHealMessageData(plan usecase.ServiceSelfHealPlan) map[string]any {
	return map[string]any{
		"Stack": plan.Stack, "Service": plan.Service, "Source": f.texts.Text("policy.source_" + plan.Policy.Source),
	}
}
