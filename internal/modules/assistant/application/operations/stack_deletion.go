package operations

import (
	"context"
	"fmt"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/deletion"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
)

func stackDecision(op OperationType) bool {
	return op == OperationStackPropose || op == OperationStackConfirm || op == OperationStackOrphan
}

func (t *Turn) collectDeletion(ctx context.Context, op PendingOperation, target string) string {
	if !t.OperationAllowed(op.Type) {
		return t.texts.Text("operation.forbidden")
	}
	stack := strings.TrimSpace(target)
	if stack == "" || strings.Contains(stack, "/") {
		t.next = &op
		return t.texts.Text("operation.stack_not_found")
	}
	plan, err := t.deletions.Current(ctx, stack)
	if err != nil {
		t.next = &op
		return t.texts.Text("operation.stack_not_found")
	}
	if (op.Type == OperationStackPropose) != (plan.ID == "") || plan.Status == "confirmed" {
		return t.texts.Text("operation.stack_phase")
	}
	var action string
	var summary strings.Builder
	switch op.Type { //nolint:exhaustive // Only stack operations reach this path.
	case OperationStackPropose:
		action = "branch"
		if plan.CanOpenPR {
			action = "pull_request"
		}
		fmt.Fprintf(&summary, "%s\n%s\n%s\n", action, strings.Join(plan.Files, ", "), plan.Diff)
	case OperationStackConfirm:
		if len(plan.Blockers) > 0 {
			return t.texts.Text("operation.stack_blocked") + " " + strings.Join(plan.Blockers, ", ")
		}
		action = "confirm"
		if plan.Status == "failed" {
			action = "retry"
		}
	case OperationStackOrphan:
		action = "orphan"
	}
	t.writeImpact(&summary, plan, op.Type)
	op.Stack = stack
	op.Decision = usecase.StackDecision{Stack: stack, ID: plan.ID, Fingerprint: plan.Fingerprint, Action: action}
	op.Stage = PendingOperationConfirmation
	t.stageConfirmation(op)
	return t.texts.Format("operation."+string(op.Type), map[string]any{"Stack": stack, "Plan": summary.String()})
}

func (t *Turn) writeImpact(summary *strings.Builder, plan deletion.Plan, op OperationType) {
	if plan.Note != "" {
		summary.WriteString(t.texts.Text("operation.stack_compose_retained") + "\n")
	}
	if len(plan.Blockers) > 0 {
		summary.WriteString(t.texts.Text("operation.stack_blocked") + " " + strings.Join(plan.Blockers, ", ") + "\n")
	}
	if plan.ID != "" {
		fmt.Fprintf(summary, "%s · %s\n", plan.ID, plan.Revision)
	}
	for _, item := range plan.Resources {
		key := "operation.stack_keep"
		if item.Remove && op != OperationStackOrphan {
			key = "operation.stack_remove"
		}
		details := item.Reason
		if item.Kind == deletion.ServiceKind || item.Kind == "job" {
			details += fmt.Sprintf(" · %d", item.Tasks)
		}
		fmt.Fprintf(
			summary,
			"%s · %s · %s · %s · %s\n",
			t.texts.Text(key),
			item.Kind,
			item.Name,
			item.ID,
			details,
		)
	}
	summary.WriteString(strings.Join(plan.URLs, "\n"))
}
