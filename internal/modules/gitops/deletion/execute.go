package deletion

import (
	"context"
	"encoding/json/v2"
	"errors"
	"slices"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

const (
	dependencyWait   = 15 * time.Second
	executionTimeout = 15 * time.Minute
	inventoryTimeout = 30 * time.Second
	removeTimeout    = 5 * time.Second
)

// Execute runs exclusively on the stack queue. Re-inventory between individual
// calls so recovery can skip missing IDs without ever acting on replacements.
func (s *Service) Execute(ctx context.Context, stack, id string) error {
	run, cancel := context.WithTimeout(ctx, executionTimeout)
	defer cancel()
	err := s.execute(run, stack, id)
	if !errors.Is(run.Err(), context.DeadlineExceeded) || ctx.Err() != nil {
		return err
	}
	// The operation exhausted its own budget. Shutdown, in contrast, leaves
	// the approved plan resumable on the next successful sync.
	d, readErr := s.repo.get(ctx, id)
	if readErr != nil || d.Stack != stack || d.Status != confirmed {
		return err
	}
	return s.fail(ctx, d, "docker")
}

func (s *Service) execute(ctx context.Context, stack, id string) error {
	var deadline time.Time
	removed := make(map[string]bool)
	for ctx.Err() == nil {
		done, retry, err := s.step(ctx, stack, id, removed, !deadline.IsZero() && time.Now().After(deadline))
		if err != nil || done {
			return err
		}
		if !retry {
			deadline = time.Time{}
			continue
		}
		if deadline.IsZero() {
			deadline = time.Now().Add(dependencyWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return ctx.Err()
}

func (s *Service) step(ctx context.Context, stack, id string,
	removed map[string]bool, expired bool) (bool, bool, error) {
	revision := s.currentRevision()
	if revision == "" {
		return true, false, nil
	}
	d, err := s.repo.get(ctx, id)
	if errors.Is(err, ErrConflict) {
		return true, false, nil
	}
	if err != nil {
		return true, false, err
	}
	if d.Stack != stack || d.Status != confirmed {
		return true, false, nil
	}
	a, err := d.approval()
	if err != nil {
		return true, false, err
	}
	p := summary(d)
	// Keep approved identities visible if their ownership labels disappear.
	p.watched, p.acceptedRevision = a.Targets, revision
	inventoryErr := s.inventory(ctx, &p, d.Instance)

	// A reload can proceed during inventory. Only the final validation and
	// one bounded mutation must be serialized with accepting a new source.
	s.gate.RLock()
	defer s.gate.RUnlock()
	if s.revision != revision {
		return s.revision == "", false, nil
	}
	if err = s.check(ctx, d); err != nil {
		return true, false, err
	}
	if inventoryErr != nil {
		return true, false, s.fail(ctx, d, "inventory")
	}
	if slices.Contains(p.Blockers, "paused") {
		return true, false, nil
	}
	next, valid := remaining(a.Targets, p.Resources)
	if !valid || len(p.Blockers) > 0 {
		return true, false, s.fail(ctx, d, "changed")
	}
	if next == nil {
		return true, false, s.repo.db.WithinTransaction(
			ctx,
			func(ctx context.Context) error { return s.finish(ctx, d, events.TypeStackDeleted, d.Actor, nil) },
		)
	}
	return s.removeNext(ctx, d, a, next, removed, expired)
}

func (s *Service) removeNext(ctx context.Context, d row, a approval, next *Resource,
	removed map[string]bool, expired bool) (bool, bool, error) {
	var err error
	// Do not issue a second successful remove while Swarm converges.
	if removed[next.ID] {
		if expired {
			return true, false, s.fail(ctx, d, "docker")
		}
		return false, true, nil
	}
	if !a.Started {
		a.Started = true
		raw, encodeErr := json.Marshal(a)
		if encodeErr != nil {
			return true, false, encodeErr
		}
		started := d
		started.Payload = string(raw)
		if err = s.repo.change(ctx, d, &started); err != nil {
			return true, false, err
		}
		d = started
	}
	if err = s.remove(ctx, d.Stack, *next); err != nil {
		if errors.Is(err, ErrConflict) {
			return true, false, s.fail(ctx, d, "changed")
		}
		if errors.Is(err, swarm.ErrServiceNotFound) {
			removed[next.ID] = true
			return false, false, nil
		}
		if !expired && next.Kind != ServiceKind && next.Kind != jobKind {
			return false, true, nil
		}
		return true, false, s.fail(ctx, d, "docker")
	}
	removed[next.ID] = true
	return false, false, nil
}

func remaining(approved, live []Resource) (*Resource, bool) {
	var next *Resource
	for _, r := range live {
		if !r.Remove {
			if slices.ContainsFunc(approved, func(x Resource) bool {
				return x.Remove && x.matches(r.Kind, r.Name, r.ID)
			}) {
				return nil, false
			}
			continue
		}
		if !slices.Contains(approved, r) {
			return nil, false
		}
		if next == nil || rank(r.Kind) < rank(next.Kind) {
			next = &r
		}
	}
	return next, true
}

func rank(kind string) int {
	const networkLast = 2
	switch kind {
	case ServiceKind, jobKind:
		return 0
	case "network":
		return networkLast
	default:
		return 1
	}
}

func (s *Service) remove(ctx context.Context, stack string, r Resource) error {
	ctx, cancel := context.WithTimeout(ctx, removeTimeout)
	defer cancel()
	switch r.Kind {
	case ServiceKind, jobKind:
		// The initial service list predates all dependency lookups. Recheck
		// mutable ownership and prune labels immediately before removal by ID.
		live, err := s.swarm.Services.Inspect(ctx, r.ID)
		if err != nil {
			return err
		}
		check := Plan{Stack: stack}
		if !check.service(swarm.StackService{ID: live.ID, FullName: live.Spec.Name, Labels: live.Spec.Labels}) ||
			len(check.Blockers) != 0 {
			return ErrConflict
		}
		actual := check.Resources[0]
		if actual.ID != r.ID || actual.Name != r.Name || actual.Kind != r.Kind || actual.Evidence != r.Evidence {
			return ErrConflict
		}
		return s.swarm.Services.Remove(ctx, r.ID)
	case "config":
		return s.swarm.Configs.Remove(ctx, r.ID)
	case "secret":
		return s.swarm.Secrets.Remove(ctx, r.ID)
	case "network":
		return s.swarm.Networks.Remove(ctx, r.ID)
	default:
		return ErrConflict
	}
}

func (s *Service) fail(ctx context.Context, d row, reason string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.repo.db.WithinTransaction(ctx, func(ctx context.Context) error {
		failed := d
		failed.Error, failed.Status = reason, "failed"
		if err := s.repo.change(ctx, d, &failed); err != nil {
			return err
		}
		return s.publish(ctx, failed, events.TypeStackDeletionFailed, reason)
	})
}
