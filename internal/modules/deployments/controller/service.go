package controller

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

// ErrInconsistentDeployment means the persisted deployment cannot be retried.
var ErrInconsistentDeployment = errors.New("deployment row and payload are inconsistent")

// Publisher persists deployment domain events in the caller's transaction.
type Publisher interface {
	Publish(context.Context, events.Event) error
}

// Service owns deployment and attempt lifecycle persistence.
type Service struct {
	db     storage.Database
	store  *deploymentstore.Store
	events Publisher
	now    func() time.Time
}

// ServiceOption configures a deployment service.
type ServiceOption func(*Service)

// WithClock overrides the deployment service clock.
func WithClock(now func() time.Time) ServiceOption {
	return func(service *Service) { service.now = now }
}

// NewService creates a deployment creation service using the shared transaction infrastructure.
func NewService(db storage.Database, publisher Publisher, options ...ServiceOption) *Service {
	service := &Service{db: db, store: deploymentstore.NewStore(db), events: publisher, now: time.Now}
	for _, option := range options {
		option(service)
	}
	return service
}

// Store returns the repository shared by lifecycle operations and module consumers.
func (s *Service) Store() *deploymentstore.Store { return s.store }

const automaticRetryDelay = time.Minute
const maximumRetryDelay = time.Hour
const retryBackoffMultiplier = 2

// StartOptions controls an explicit retry of a persisted unsuccessful deployment.
type StartOptions struct {
	// ManualRetry bypasses failure classification and automatic retry backoff.
	ManualRetry bool
	// TargetServices lists services authorized for this attempt. Nil selects every desired
	// service, matching historical whole-stack Attempts; an empty list selects none.
	TargetServices []string
	// ServiceCommits retains the source revision of each selected service.
	ServiceCommits map[string]string
	// SkippedServices records caller exclusions for deployment history.
	SkippedServices []string
}

// StartIfChanged creates an attempt before the caller begins external apply.
// Unchanged non-retryable failures are suppressed. Transient failures are retried
// indefinitely with capped exponential backoff. Manual retries bypass both.
func (s *Service) StartIfChanged(
	ctx context.Context,
	stack string,
	commit string,
	file compose.File,
	sourceChanged bool,
	options ...StartOptions,
) (*deploymentmodel.Attempt, error) {
	desired, err := deploymentmodel.Prepare(file)
	if err != nil {
		return nil, err
	}
	var option StartOptions
	if len(options) > 0 {
		option = options[0]
	}
	option.TargetServices = normalizedServiceNames(option.TargetServices)
	option.SkippedServices = normalizedServiceNames(option.SkippedServices)
	for _, name := range option.TargetServices {
		if _, exists := desired.ServiceDigests[name]; !exists {
			return nil, fmt.Errorf("target service %q is absent from desired state", name)
		}
	}
	skip, err := s.canSkipStart(ctx, stack, desired, sourceChanged, option)
	if err != nil {
		return nil, err
	}
	if skip {
		return nil, nil //nolint:nilnil // Nil attempt explicitly means no deployment execution.
	}
	var result *deploymentmodel.Attempt
	err = s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		var startErr error
		result, startErr = s.startPrepared(ctx, stack, commit, desired, sourceChanged, option)
		return startErr
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// canSkipStart recognizes read-only outcomes before opening a write transaction.
// Every path that may persist state is evaluated again inside the write transaction.
func (s *Service) canSkipStart(
	ctx context.Context,
	stack string,
	desired deploymentmodel.Prepared,
	sourceChanged bool,
	options StartOptions,
) (bool, error) {
	latest, snapshot, err := s.store.Latest(ctx, stack)
	if errors.Is(err, deploymentstore.ErrNotFound) {
		return !sourceChanged && len(options.TargetServices) == 0, nil
	}
	if err != nil {
		return false, err
	}
	if snapshot.Digest != desired.Digest || snapshot.ServiceDigests == nil ||
		!maps.Equal(snapshot.ServiceDigests, desired.ServiceDigests) {
		return false, nil
	}
	_, skip, err := s.planExistingStart(ctx, latest, snapshot, options)
	return skip, err
}

func (s *Service) startPrepared(
	ctx context.Context,
	stack string,
	commit string,
	desired deploymentmodel.Prepared,
	sourceChanged bool, options StartOptions,
) (*deploymentmodel.Attempt, error) {
	latest, latestDesired, err := s.store.Latest(ctx, stack)
	if errors.Is(err, deploymentstore.ErrNotFound) {
		if !sourceChanged && len(options.TargetServices) == 0 {
			return nil, nil //nolint:nilnil // Nil attempt explicitly means no deployment execution.
		}
		return s.createDeployment(ctx, stack, commit, desired, options)
	}
	if err != nil {
		return nil, err
	}
	if latestDesired.Digest == desired.Digest && latestDesired.ServiceDigests == nil {
		// Snapshots recorded before per-service digests describe the same effective
		// state. Adopting the current digests keeps an upgrade from redeploying it.
		// The whole-stack digest omits mount order, so services with ordered mounts
		// stay unconfirmed and are deployed once.
		unconfirmed := slices.Clone(desired.OrderedMountServices)
		if err = s.store.AdoptServiceDigests(ctx, latest.ID, desired.ServiceDigests, unconfirmed); err != nil {
			return nil, err
		}
		latestDesired.ServiceDigests = maps.Clone(desired.ServiceDigests)
		latestDesired.UnconfirmedServices = unconfirmed
	}
	// Service digests also capture order-sensitive mounts omitted by the whole-stack digest.
	if latestDesired.Digest == desired.Digest && maps.Equal(latestDesired.ServiceDigests, desired.ServiceDigests) {
		return s.startExisting(ctx, latest, latestDesired, desired, commit, options)
	}
	removedServices := desiredServiceRemovals(latestDesired.Definition, desired.Definition)
	if err = s.supersedePrevious(ctx, latest); err != nil {
		return nil, err
	}
	if latest.Status == deploymentmodel.Running {
		// Supersession persists conservative verification obligations on interruption.
		// Inherit the committed state rather than the stale Running snapshot.
		latest, err = s.store.Get(ctx, latest.ID)
		if err != nil {
			return nil, err
		}
	}
	verification := inheritedVerification(latest, desired.Definition)
	attempt, err := s.createDeployment(ctx, stack, commit, desired, options, verification)
	if err != nil {
		return nil, err
	}
	for _, serviceName := range removedServices {
		if err = s.events.Publish(ctx, &events.ServiceRemovedFromDesired{
			StackName: stack, ServiceName: serviceName, Commit: commit,
		}); err != nil {
			return nil, err
		}
	}
	return attempt, nil
}

func desiredServiceRemovals(previous, current compose.File) []string {
	currentNames := make(map[string]struct{}, len(current.Compose.Services))
	for _, service := range current.Compose.Services {
		currentNames[service.Name] = struct{}{}
	}
	removed := make([]string, 0)
	for _, service := range previous.Compose.Services {
		if _, exists := currentNames[service.Name]; !exists {
			removed = append(removed, service.Name)
		}
	}
	sort.Strings(removed)
	return removed
}

func (s *Service) startExisting(
	ctx context.Context,
	latest deploymentmodel.Deployment,
	snapshot deploymentmodel.Prepared,
	desired deploymentmodel.Prepared,
	commit string,
	options StartOptions,
) (*deploymentmodel.Attempt, error) {
	targets, skip, err := s.planExistingStart(ctx, latest, snapshot, options)
	if err != nil {
		return nil, err
	}
	if skip {
		return nil, nil //nolint:nilnil // Nil attempt explicitly means no deployment execution.
	}
	options.TargetServices = targets
	if latest.Status == deploymentmodel.Succeeded {
		verification := inheritedVerification(latest, desired.Definition)
		return s.createDeployment(ctx, latest.Stack, commit, desired, options, verification)
	}
	// A retry with no remaining targets still retries cleanup.
	number := latest.AttemptCount + 1
	if len(latest.Attempts) == 0 {
		if err = s.persistHistoricalAttempt(ctx, latest); err != nil {
			return nil, err
		}
		number = 2
	}
	attempt := newAttempt(latest.ID, number, s.now())
	setAttemptTargets(&attempt, desired, commit, options)
	if err = s.store.StartAttempt(ctx, latest, attempt); err != nil {
		return nil, err
	}
	return &attempt, nil
}

func (s *Service) planExistingStart(
	ctx context.Context,
	latest deploymentmodel.Deployment,
	snapshot deploymentmodel.Prepared,
	options StartOptions,
) ([]string, bool, error) {
	switch latest.Status {
	case deploymentmodel.Running:
		return nil, true, nil
	case deploymentmodel.Succeeded:
	case deploymentmodel.Failed, deploymentmodel.Interrupted:
		if !options.ManualRetry && !s.automaticRetryAllowed(latest) {
			return nil, true, nil
		}
	case deploymentmodel.Superseded:
		return nil, false, ErrInconsistentDeployment
	default:
		return nil, false, fmt.Errorf("unsupported deployment status %q", latest.Status)
	}
	targets, err := s.unappliedTargets(ctx, latest, snapshot, options.TargetServices)
	if err != nil {
		return nil, false, err
	}
	return targets, latest.Status == deploymentmodel.Succeeded && len(targets) == 0, nil
}

// automaticRetryAllowed relies only on persisted details and caps delay without
// capping attempt count or overflowing the duration calculation.
func (s *Service) automaticRetryAllowed(latest deploymentmodel.Deployment) bool {
	if !latest.Retryable || latest.FinishedAt == nil {
		return false
	}
	delay := automaticRetryDelay
	for attempt := 1; attempt < latest.AttemptCount && delay < maximumRetryDelay; attempt++ {
		delay = min(delay*retryBackoffMultiplier, maximumRetryDelay)
	}
	return !s.now().Before(latest.FinishedAt.Add(delay))
}

func (s *Service) supersedePrevious(
	ctx context.Context,
	latest deploymentmodel.Deployment,
) error {
	if latest.Status != deploymentmodel.Running {
		return nil
	}
	attempt, err := s.runningAttempt(ctx, latest)
	if err != nil {
		return err
	}
	return s.Complete(ctx, attempt.ID, Completion{Outcome: CompletionProcessInterrupted})
}

func (s *Service) runningAttempt(
	ctx context.Context,
	deployment deploymentmodel.Deployment,
) (deploymentmodel.Attempt, error) {
	if len(deployment.Attempts) > 0 {
		return deployment.Attempts[0], nil
	}
	attempt := newAttempt(deployment.ID, 1, deployment.StartedAt)
	if err := s.store.InsertLegacyAttempt(ctx, attempt); err != nil {
		return deploymentmodel.Attempt{}, err
	}
	return attempt, nil
}

// persistHistoricalAttempt records a legacy failed or interrupted execution
// before its Deployment is updated for a retry.
func (s *Service) persistHistoricalAttempt(ctx context.Context, deployment deploymentmodel.Deployment) error {
	attempt := newAttempt(deployment.ID, 1, deployment.StartedAt)
	finishedAt := deployment.StartedAt.UTC()
	if deployment.FinishedAt != nil {
		finishedAt = deployment.FinishedAt.UTC()
	}
	attempt.Status, attempt.FinishedAt, attempt.ErrorCode = deployment.Status, &finishedAt, deployment.ErrorCode
	attempt.Phase, attempt.ApplyStatus = deployment.Phase, deployment.ApplyStatus
	attempt.VerificationStatus, attempt.CleanupStatus = deployment.VerificationStatus, deployment.CleanupStatus
	attempt.ActualStateStatus, attempt.ObservedAt = deployment.ActualStateStatus, deployment.ObservedAt
	attempt.ErrorDiagnostic, attempt.Retryable = deployment.ErrorDiagnostic, deployment.Retryable
	// Legacy rows have no source timestamps for their intermediate stages.
	attempt.Stages = nil
	return s.store.InsertLegacyAttempt(ctx, attempt)
}

func (s *Service) createDeployment(
	ctx context.Context,
	stack string,
	commit string,
	desired deploymentmodel.Prepared,
	options StartOptions,
	unresolved ...deploymentmodel.Verification,
) (*deploymentmodel.Attempt, error) {
	d, attempt, err := s.newDeployment(ctx, stack, commit, desired, options)
	if err != nil {
		return nil, err
	}
	if len(unresolved) > 0 {
		d.Verification = unresolved[0]
	}
	if err = s.store.CreateDeployment(ctx, d, desired, attempt); err != nil {
		return nil, err
	}
	return &attempt, nil
}

func (s *Service) newDeployment(
	ctx context.Context,
	stack string,
	commit string,
	desired deploymentmodel.Prepared,
	options StartOptions,
) (deploymentmodel.Deployment, deploymentmodel.Attempt, error) {
	basis, basisKind, basisID, err := s.comparisonBasis(ctx, stack)
	if err != nil {
		return deploymentmodel.Deployment{}, deploymentmodel.Attempt{}, err
	}
	changes := deploymentmodel.Compare(basis, desired)
	summary, resources := deploymentmodel.Summarize(changes)
	id := uuid.NewString()
	attempt := newAttempt(id, 1, s.now())
	setAttemptTargets(&attempt, desired, commit, options)
	d := deploymentmodel.Deployment{
		ID: id, Stack: stack, Commit: commit, Status: deploymentmodel.Running, StartedAt: attempt.StartedAt,
		Phase:              deploymentmodel.PhaseApply,
		ApplyStatus:        deploymentmodel.StageRunning,
		VerificationStatus: deploymentmodel.StagePending,
		CleanupStatus:      deploymentmodel.StagePending,
		ActualStateStatus:  deploymentmodel.ActualStateUnknown,
		ComparisonBasis:    basisKind,
		ComparisonStatus:   deploymentmodel.ComparisonUnknown,
		BasisDeploymentID:  basisID,
		Summary:            summary,
		Resources:          resources,
		Changes:            changes,
		DiffAvailable:      true,
		LatestAttemptID:    attempt.ID,
		AttemptCount:       1,
	}
	return d, attempt, nil
}

func newAttempt(deploymentID string, number int, now time.Time) deploymentmodel.Attempt {
	startedAt := now.UTC()
	return deploymentmodel.Attempt{
		ID: uuid.NewString(), DeploymentID: deploymentID, Number: number, Status: deploymentmodel.Running,
		StartedAt: startedAt, Phase: deploymentmodel.PhaseApply, ApplyStatus: deploymentmodel.StageRunning,
		VerificationStatus: deploymentmodel.StagePending,
		CleanupStatus:      deploymentmodel.StagePending,
		ActualStateStatus:  deploymentmodel.ActualStateUnknown,
		Stages: []deploymentmodel.StageExecution{{
			Phase: deploymentmodel.PhaseApply, Status: deploymentmodel.StageRunning, StartedAt: startedAt,
		}},
	}
}

// AdvanceStage records a running Attempt crossing an owned execution-stage boundary.
func (s *Service) AdvanceStage(
	ctx context.Context,
	attemptID string,
	next deploymentmodel.Phase,
	verificationStatus deploymentmodel.StageStatus,
) error {
	return s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		attempt, err := s.store.GetAttempt(ctx, attemptID)
		if err != nil {
			return err
		}
		deployment, err := s.store.Get(ctx, attempt.DeploymentID)
		if err != nil {
			return err
		}
		if attempt.Status != deploymentmodel.Running || deployment.Status != deploymentmodel.Running ||
			deployment.LatestAttemptID != attempt.ID {
			return deploymentstore.ErrNotRunning
		}
		if err = advanceAttemptStage(&attempt, next, verificationStatus, s.now().UTC()); err != nil {
			return err
		}
		return s.store.UpdateRunningStage(ctx, deployment, attempt)
	})
}

func advanceAttemptStage(
	attempt *deploymentmodel.Attempt,
	next deploymentmodel.Phase,
	verificationStatus deploymentmodel.StageStatus,
	at time.Time,
) error {
	previousStatus := deploymentmodel.StageSucceeded
	switch {
	case attempt.Phase == deploymentmodel.PhaseApply && next == deploymentmodel.PhaseVerification:
		attempt.ApplyStatus = deploymentmodel.StageSucceeded
		attempt.VerificationStatus = deploymentmodel.StageRunning
	case attempt.Phase == deploymentmodel.PhaseVerification && next == deploymentmodel.PhaseCleanup:
		if verificationStatus != deploymentmodel.StageSucceeded && verificationStatus != deploymentmodel.StageSkipped {
			return fmt.Errorf("cleanup requires succeeded or skipped verification, got %q", verificationStatus)
		}
		previousStatus = verificationStatus
		attempt.VerificationStatus = verificationStatus
		attempt.CleanupStatus = deploymentmodel.StageRunning
	default:
		return fmt.Errorf("invalid deployment stage transition %q -> %q", attempt.Phase, next)
	}
	if len(attempt.Stages) == 0 {
		attempt.Stages = append(attempt.Stages, deploymentmodel.StageExecution{
			Phase: attempt.Phase, Status: previousStatus, StartedAt: attempt.StartedAt,
		})
	}
	current := &attempt.Stages[len(attempt.Stages)-1]
	if current.Phase != attempt.Phase || current.FinishedAt != nil {
		return fmt.Errorf("invalid current deployment stage %q for phase %q", current.Phase, attempt.Phase)
	}
	finishedAt := at
	current.Status, current.FinishedAt = previousStatus, &finishedAt
	attempt.Stages = append(attempt.Stages, deploymentmodel.StageExecution{
		Phase: next, Status: deploymentmodel.StageRunning, StartedAt: at,
	})
	attempt.Phase = next
	return nil
}

func (s *Service) comparisonBasis(
	ctx context.Context,
	stack string,
) (deploymentmodel.Prepared, deploymentmodel.ComparisonBasis, string, error) {
	baseline, err := s.store.Baseline(ctx, stack)
	if errors.Is(err, deploymentstore.ErrNotFound) {
		return deploymentmodel.Prepared{}, deploymentmodel.BasisNone, "", nil
	}
	if err != nil {
		return deploymentmodel.Prepared{}, "", "", err
	}
	id, err := s.store.BaselineDeploymentID(ctx, stack)
	return baseline, deploymentmodel.BasisSuccessfulBaseline, id, err
}

// SaveInitJobExecution stores one observational Init Job execution result.
func (s *Service) SaveInitJobExecution(ctx context.Context, execution deploymentmodel.InitJobExecution) error {
	return s.store.SaveInitJobExecution(ctx, execution)
}

// Inspect reads one attempt and its owning stack in a consistent transaction.
func (s *Service) Inspect(ctx context.Context, id string) (deploymentmodel.Attempt, error) {
	var result deploymentmodel.Attempt
	err := s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		var err error
		result, err = s.store.GetAttempt(ctx, id)
		if err != nil {
			return err
		}
		deployment, err := s.store.Get(ctx, result.DeploymentID)
		if err == nil {
			result.Stack = deployment.Stack
		}
		return err
	})
	return result, err
}

// InterruptRunning recovers unfinished attempts without inventing successful completion.
func (s *Service) InterruptRunning(ctx context.Context) error {
	return s.db.WithinTransaction(ctx, func(ctx context.Context) error {
		return s.interruptRunning(ctx)
	})
}

func (s *Service) interruptRunning(ctx context.Context) error {
	running, err := s.store.RunningAttempts(ctx, "")
	if err != nil {
		return err
	}
	legacy, err := s.store.LegacyRunning(ctx, "")
	if err != nil {
		return err
	}
	for _, deployment := range legacy {
		attempt, materializeErr := s.runningAttempt(ctx, deployment)
		if materializeErr != nil {
			return materializeErr
		}
		running = append(running, attempt)
	}
	return s.interruptAttempts(ctx, running)
}

func (s *Service) interruptAttempts(ctx context.Context, attempts []deploymentmodel.Attempt) error {
	state, err := (Completion{Outcome: CompletionProcessInterrupted}).state()
	if err != nil {
		return err
	}
	for _, attempt := range attempts {
		synchronized, syncErr := s.store.SynchronizeRunningAttempt(ctx, attempt)
		if syncErr != nil {
			return syncErr
		}
		if !synchronized {
			if err = s.complete(ctx, attempt.ID, state); err != nil {
				return err
			}
		}
	}
	return nil
}

func inheritedVerification(previous deploymentmodel.Deployment, desired compose.File) deploymentmodel.Verification {
	names := unresolvedServices(previous, desired)
	return deploymentmodel.Verification{
		Known: true, UnresolvedServices: names, Generations: unresolvedGenerations(previous.Verification, names),
	}
}

// unresolvedServices filters durable obligations only when a service leaves desired state.
// Rows written before this metadata existed must be treated conservatively.
func unresolvedServices(previous deploymentmodel.Deployment, desired compose.File) []string {
	names := previous.Verification.UnresolvedServices
	failed := previous.Status == deploymentmodel.Failed || previous.Status == deploymentmodel.Interrupted
	if !previous.Verification.Known && failed {
		return desiredServiceNames(desired)
	}
	result := make([]string, 0, len(names))
	for _, name := range desiredServiceNames(desired) {
		if slices.Contains(names, name) {
			result = append(result, name)
		}
	}
	return result
}

func desiredServiceNames(desired compose.File) []string {
	names := make([]string, 0, len(desired.Compose.Services))
	for _, service := range desired.Compose.Services {
		names = append(names, service.Name)
	}
	return names
}
