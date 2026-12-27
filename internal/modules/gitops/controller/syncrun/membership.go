package syncrun

import (
	"context"
	"maps"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
)

// Configuration is already accepted even if network reconciliation fails later.
// Commit the membership transition and its outbox publications together.
func (r *Runner) acceptStacks(
	ctx context.Context, stacks []config.StackSpec, revision string, reason TriggerReason,
) error {
	active := make(map[string]bool, len(stacks))
	for _, stack := range stacks {
		active[stack.Name] = true
	}
	// Avoid rewriting the entire runtime on ordinary syncs with unchanged membership.
	if r.accepted != nil && maps.Equal(r.accepted, active) {
		return nil
	}
	var recorded bool
	err := r.db.WithinTransaction(ctx, func(ctx context.Context) error {
		var orphaned []string
		if err := r.stateStore.Update(ctx, func(rt *model.Runtime) {
			// Local interval runs can still check drift during a Git outage.
			if reason != TriggerInterval || rt.GitPullFailure == nil {
				orphaned = rt.AcceptStacks(active, r.source)
				recorded = true
			}
		}); err != nil {
			return err
		}
		for _, name := range orphaned {
			if err := r.event.Publish(ctx, &events.StackOrphaned{StackName: name, Revision: revision}); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && recorded {
		r.accepted = active
	}
	return err
}
