// Package deletion owns GitOps removal requests and confirmed Swarm operations.
package deletion

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/syncpause"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

const (
	// ServiceKind identifies a long-running managed service in a plan.
	ServiceKind = "service"
	confirmed   = "confirmed"
	jobKind     = "job"
	interrupted = "execution interrupted by source change"
)

var (
	ErrConflict  = errors.New("stack deletion changed, refresh and review the plan")
	ErrTarget    = errors.New("GitOps stack not found")
	ErrInventory = errors.New("cannot verify live stack inventory")
	ErrProposal  = errors.New("cannot prepare stack removal from the Git write base")
)

type Service struct {
	repo        repository
	runtime     *modelstore.SQLStore
	deployments *deploymentstore.Store
	pauses      *syncpause.Service
	bus         dispatcher.Dispatcher
	swarm       *swarm.Swarm
	stacks      config.StackProvider
	cfg         *config.Config
	source      string
	// Serializes acceptance against each individual irreversible step, never a whole rollout.
	gate  sync.RWMutex
	ready bool
	busy  func(string) bool
}

func New(
	cfg *config.Config,
	db storage.Database,
	stacks config.StackProvider,
	runtime *modelstore.SQLStore,
	deployments *deploymentstore.Store,
	pauses *syncpause.Service,
	bus dispatcher.Dispatcher,
	docker *swarm.Swarm,
) *Service {
	spec := cfg.Spec.GitOps
	return &Service{
		cfg:         cfg,
		repo:        repository{db},
		stacks:      stacks,
		runtime:     runtime,
		deployments: deployments,
		pauses:      pauses,
		bus:         bus,
		swarm:       docker,
		source:      fingerprint(git.RepositoryIdentifier(spec.Git.Repository), spec.Git.Branch, spec.Stacks.File),
	}
}

func fingerprint(parts ...any) string {
	data, err := json.Marshal(parts, json.Deterministic(true))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// BindQueue supplies the per-stack admission check before the controller starts.
func (s *Service) BindQueue(busy func(string) bool) { s.busy = busy }

// BeginReload prevents a pending Docker step racing acceptance of a restored stack.
func (s *Service) BeginReload() func() {
	s.gate.Lock()
	s.ready = false
	return s.gate.Unlock
}

func (s *Service) publish(ctx context.Context, d row, kind events.Type, reason string) error {
	e := &events.StackDeletion{
		Kind:      kind,
		RequestID: d.ID,
		StackName: d.Stack,
		Revision:  d.Revision,
		Actor:     d.Actor,
		Reason:    reason,
	}
	web := s.cfg.Spec.Web
	if web.Origin != "" && reason != interrupted &&
		(kind == events.TypeStackDeletionPending ||
			kind == events.TypeStackDeletionConfirmed || kind == events.TypeStackDeletionFailed) {
		e.URL = weblinks.NewRouter(web.Origin, web.BasePath).StackDeletion(d.Stack, d.ID)
	}
	return s.bus.Publish(ctx, e)
}

// Accept runs under the reload gate with queue admission paused. The marker on
// each runtime instance proves prior admission, even for an as yet unstarted job.
func (s *Service) Accept(ctx context.Context, revision string) ([]Plan, error) {
	var work []Plan
	active := map[string]bool{}
	for _, spec := range s.stacks.Stacks() {
		active[spec.Name] = true
	}
	err := s.repo.db.WithinTransaction(ctx, func(ctx context.Context) error {
		rt, err := s.runtime.Read(ctx)
		if err != nil {
			return err
		}
		rows, err := s.repo.list(ctx)
		if err != nil {
			return err
		}
		for _, d := range rows {
			st, exists := rt.Stacks[d.Stack]
			if !exists || st.ID != d.Instance {
				return ErrConflict
			}
			if active[d.Stack] || d.Source != s.source {
				if err = s.restore(ctx, &rt, d); err != nil {
					return err
				}
			} else if d.Status == confirmed {
				work = append(work, Plan{Stack: d.Stack, ID: d.ID})
			}
		}
		return s.admit(ctx, rt, active, revision)
	})
	s.ready = err == nil
	return work, err
}

// List returns request identities without reading Docker or modifying state.
func (s *Service) List(ctx context.Context) ([]Plan, error) {
	rows, err := s.repo.list(ctx)
	if err != nil {
		return nil, err
	}
	var result []Plan
	for _, d := range rows {
		if d.Source == s.source {
			result = append(result, summary(d))
		}
	}
	return result, nil
}

func summary(d row) Plan {
	return Plan{Stack: d.Stack, ID: d.ID, Revision: d.Revision, Status: d.Status, LastError: d.Error}
}

func (s *Service) check(ctx context.Context, d row) error {
	if !s.ready || d.Source != s.source ||
		slices.ContainsFunc(s.stacks.Stacks(), func(st config.StackSpec) bool { return st.Name == d.Stack }) {
		return ErrConflict
	}
	rt, err := s.runtime.Read(ctx)
	if err != nil {
		return err
	}
	st, ok := rt.Stacks[d.Stack]
	if !ok || st.ID != d.Instance || st.Accepted != "" {
		return ErrConflict
	}
	return nil
}

func (s *Service) review(ctx context.Context, d row) (Plan, error) {
	if err := s.check(ctx, d); err != nil {
		return Plan{}, err
	}
	p := summary(d)
	if err := s.inventory(ctx, &p, d.Instance); err != nil {
		return Plan{}, ErrInventory
	}
	if d.Status != confirmed && s.busy(d.Stack) {
		p.Blockers = append(p.Blockers, "busy")
	}
	p.Fingerprint = fingerprint(d.ID, d.Source, d.Instance, d.Status, d.Confirmed, p.Resources, p.Blockers)
	return p, nil
}

func (s *Service) Review(ctx context.Context, stack, id string) (Plan, error) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	d, err := s.repo.get(ctx, id)
	if err != nil {
		return Plan{}, err
	}
	if d.Stack != stack {
		return Plan{}, ErrConflict
	}
	return s.review(ctx, d)
}

// Decide commits a fresh, server-calculated set of exact targets. No Docker writes here.
func (s *Service) Decide(ctx context.Context, stack, id, action, expected, actor string) (Plan, error) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	d, err := s.repo.get(ctx, id)
	if err != nil {
		return Plan{}, err
	}
	if d.Stack != stack || d.Status == confirmed || s.busy(stack) {
		return Plan{}, ErrConflict
	}
	p, err := s.review(ctx, d)
	if err != nil {
		return Plan{}, err
	}
	if p.Fingerprint != expected {
		return Plan{}, ErrConflict
	}
	next := d
	next.Actor = actor
	err = s.repo.db.WithinTransaction(ctx, func(ctx context.Context) error {
		return s.commitDecision(ctx, d, &next, p, action)
	})
	return summary(next), err
}

func (s *Service) finish(ctx context.Context, d row, kind events.Type, actor string) error {
	if err := s.repo.change(ctx, d, nil); err != nil {
		return err
	}
	if err := s.deployments.ForgetBaseline(ctx, d.Stack); err != nil {
		return err
	}
	if err := syncpause.NewRepository(s.repo.db).ClearStack(ctx, d.Stack); err != nil {
		return err
	}
	if err := s.runtime.Update(ctx, func(rt *model.Runtime) { delete(rt.Stacks, d.Stack) }); err != nil {
		return err
	}
	d.Actor = actor
	return s.publish(ctx, d, kind, "")
}

func (s *Service) restore(ctx context.Context, rt *model.Runtime, d row) error {
	a, err := d.approval()
	if err != nil {
		return err
	}
	if err = s.repo.change(ctx, d, nil); err != nil {
		return err
	}
	kind, reason := events.TypeStackDeletionCancelled, "stack restored before execution"
	if d.Source != s.source {
		reason = "Git source changed"
	}
	if a.Started {
		kind, reason = events.TypeStackDeletionFailed, interrupted
		if err = s.deployments.ForgetBaseline(ctx, d.Stack); err != nil {
			return err
		}
		delete(rt.Stacks, d.Stack)
	}
	return s.publish(ctx, d, kind, reason)
}

func (s *Service) admit(ctx context.Context, rt model.Runtime, active map[string]bool, revision string) error {
	for name, st := range rt.Stacks {
		if active[name] || st.Accepted == "" {
			continue
		}
		if st.Accepted == s.source {
			d := row{
				ID:       uuid.NewString(),
				Stack:    name,
				Instance: st.ID,
				Source:   s.source,
				Revision: revision,
				Created:  time.Now().UTC(),
				Status:   "pending",
				Payload:  "{}",
			}
			if err := s.repo.insert(ctx, d); err != nil {
				return err
			}
			if err := s.publish(ctx, d, events.TypeStackDeletionPending, "awaiting confirmation"); err != nil {
				return err
			}
		}
		st.Accepted = ""
		rt.Stacks[name] = st
	}
	for name := range active {
		st, ok := rt.Stacks[name]
		if !ok {
			st.ID = uuid.NewString()
		}
		st.Accepted = s.source
		rt.Stacks[name] = st
	}

	return s.runtime.Save(ctx, rt)
}

func (s *Service) commitDecision(ctx context.Context, d row, next *row, p Plan, action string) error {
	if err := s.check(ctx, d); err != nil {
		return err
	}
	if action == "orphan" {
		next.Status = "orphaned"
		return s.finish(ctx, d, events.TypeStackOrphaned, next.Actor)
	}
	valid := action == "confirm" && d.Status == "pending" || action == "retry" && d.Status == "failed"
	if len(p.Blockers) > 0 || !valid {
		return ErrConflict
	}
	a, err := d.approval()
	if err != nil {
		return err
	}
	a.Targets = p.Resources
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	next.Payload, next.Status, next.Confirmed, next.Error = string(raw), confirmed, &now, ""
	if err = s.repo.change(ctx, d, next); err != nil {
		return err
	}
	return s.publish(ctx, *next, events.TypeStackDeletionConfirmed, "queued")
}
