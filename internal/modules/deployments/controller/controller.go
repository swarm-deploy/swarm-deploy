package controller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/waiter"
	deploymentmodel "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/domain"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/pruner"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

const (
	deploymentExecutionTimeout   = 15 * time.Minute
	completionPersistenceTimeout = 5 * time.Second
	initJobPersistenceTimeout    = 2 * time.Second
	stagePersistenceTimeout      = 2 * time.Second
)

// ErrRegistryAuthRefresh marks credential maintenance failure without a deployment Attempt.
var ErrRegistryAuthRefresh = errors.New("registry authentication maintenance failed")

// ErrConvergenceFailed identifies a confirmed terminal failure rather than an unknown execution outcome.
var ErrConvergenceFailed = waiter.ErrConvergenceFailed

// Executor is the synchronous public deployment execution boundary.
type Executor interface {
	// Execute runs and completes one stack deployment when the desired state needs an Attempt.
	Execute(context.Context, ExecuteRequest) (ExecuteResult, error)
	// ExecuteService runs one service remediation without creating a stack Deployment.
	ExecuteService(context.Context, ExecuteServiceRequest) (deployer.Result, error)
	// Recover interrupts unfinished Attempts left by a previous process.
	Recover(context.Context) error
}

// ServicePruner removes services absent from a desired stack state.
type ServicePruner interface {
	// Prune removes eligible orphaned services and returns their names.
	Prune(context.Context, pruner.PruneServicesRequest) ([]string, error)
}

// ExecuteRequest contains the effective desired state and execution inputs prepared by GitOps.
type ExecuteRequest struct {
	// TargetServices lists services to apply. Nil selects every desired service;
	// an empty list selects none while still pruning against the full desired state.
	TargetServices []string
	// ServiceCommits identifies the source commit of each target service.
	ServiceCommits map[string]string
	// Stack contains stack identity and prune policy overrides.
	Stack config.StackSpec
	// Commit identifies the source revision that requested execution.
	Commit string
	// Desired is the effective desired state persisted for comparison and history.
	Desired compose.File
	// ManualRetry explicitly retries a failed desired state, bypassing automatic backoff.
	ManualRetry bool
	// SourceChanged reports whether GitOps observed a new source digest.
	SourceChanged bool
	// PreservedServices are retained during pruning and registry authentication refresh.
	PreservedServices []string
}

// ExecuteServiceRequest contains one drift-remediation execution.
type ExecuteServiceRequest struct {
	// VerifyOnly observes a previous remediation without applying another update.
	VerifyOnly bool
	// StackName identifies the owning stack.
	StackName string
	// SourceComposePath is the source Compose path used for resource resolution.
	SourceComposePath string
	// ServiceName identifies the service to apply.
	ServiceName string
	// Desired contains the effective desired stack.
	Desired compose.Compose
}

// ExecuteResult contains observations produced by a synchronous stack execution.
type ExecuteResult struct {
	// AppliedRevisions contains immutable receipts for services successfully executed for this desired state.
	AppliedRevisions map[string]deploymentmodel.ServiceRevision
	// Attempt is nil when the desired state did not require a new execution.
	Attempt *deploymentmodel.Attempt
	// RetryDeferred reports that failure/backoff prevented a stack deployment retry.
	RetryDeferred bool
	// UnresolvedServices must not be automatically retried by independent self-heal.
	UnresolvedServices []string
	// LiveServices is the stack observation shared with GitOps for pruning and drift analysis.
	LiveServices []swarm.StackService
	// ObservedAt is set after live state was read successfully.
	ObservedAt time.Time
	// PrunedServices contains orphaned services removed during cleanup.
	PrunedServices []string
	// Status is the terminal lifecycle status when an Attempt was executed.
	Status deploymentmodel.Status
	// ErrorCode is the stable terminal failure category.
	ErrorCode string
}

type pendingCompletion struct {
	attemptID  string
	completion Completion
}

// Controller owns synchronous deployment execution and lifecycle orchestration.
type Controller struct {
	lifecycle *Service
	deployer  deployer.StackDeployer
	services  swarm.ServiceManager
	pruner    ServicePruner
	metrics   metrics.Deploys

	pendingMu sync.Mutex
	pending   map[string]pendingCompletion
}

// NewController creates the synchronous deployment execution boundary.
func NewController(
	lifecycle *Service,
	stackDeployer deployer.StackDeployer,
	services swarm.ServiceManager,
	servicePruner ServicePruner,
	deployMetrics metrics.Deploys,
) *Controller {
	return &Controller{
		lifecycle: lifecycle, deployer: stackDeployer, services: services, pruner: servicePruner,
		metrics: deployMetrics, pending: map[string]pendingCompletion{},
	}
}

// Execute runs the complete synchronous lifecycle for one prepared desired state.
func (c *Controller) Execute(ctx context.Context, req ExecuteRequest) (ExecuteResult, error) {
	// One budget covers preparation through final observation and pruning, including all Init Jobs.
	ctx, cancel := context.WithTimeout(ctx, deploymentExecutionTimeout)
	defer cancel()
	return c.execute(ctx, req)
}

func (c *Controller) execute(ctx context.Context, req ExecuteRequest) (ExecuteResult, error) {
	if err := c.recoverPending(ctx, req.Stack.Name); err != nil {
		return ExecuteResult{}, fmt.Errorf("recover deployment completion: %w", err)
	}
	attempt, err := c.lifecycle.StartIfChanged(
		ctx, req.Stack.Name, req.Commit, req.Desired, req.SourceChanged, StartOptions{
			ManualRetry: req.ManualRetry, TargetServices: req.TargetServices, ServiceCommits: req.ServiceCommits,
			SkippedServices: req.PreservedServices,
		},
	)
	result := ExecuteResult{Attempt: attempt}
	if err != nil {
		return result, err
	}
	if attempt == nil {
		return c.unchangedResult(ctx, req)
	}

	options, err := c.stackOptions(ctx, *attempt)
	if err != nil {
		completion := Completion{Outcome: CompletionApplyFailed, Diagnostic: err, Retryable: true}
		result.Status, result.ErrorCode = deploymentmodel.Failed, completion.ErrorCode()
		completeErr := c.complete(ctx, req.Stack.Name, attempt.ID, completion)
		c.record(req, *attempt, "failed")
		return result, errors.Join(err, completeErr)
	}
	stages := attemptStages{controller: c, attemptID: attempt.ID}
	deployResult, deployErr := c.deployer.DeployStack(ctx, deployer.StackRequest{
		TargetServices:    attempt.TargetServices,
		StackName:         req.Stack.Name,
		SourceComposePath: req.Desired.Path,
		Desired:           req.Desired.Compose,
		Options:           options,
		BeforeUpdate: func(
			ctx context.Context, name string, generation deploymentmodel.UpdateGeneration,
		) (func(context.Context) error, error) {
			return c.lifecycle.RecordUpdateGeneration(ctx, attempt.ID, name, generation)
		},
		OnVerificationStart: stages.startVerification,
	})
	c.persistInitJobs(ctx, attempt.ID, deployResult.InitJobs)
	deployErr = executionError(ctx, deployErr)
	if deployErr != nil {
		completion := classifyExecutionFailure(deployErr)
		completion.Verification = deployResult.Verification
		result.Status, result.ErrorCode = completionStatus(completion), completion.ErrorCode()
		completeErr := c.complete(ctx, req.Stack.Name, attempt.ID, completion)
		c.record(req, *attempt, "failed")
		return result, errors.Join(deployErr, completeErr)
	}
	stages.afterDeploy(ctx)

	live, observeErr := c.services.ListServices(ctx, swarm.ListServicesFilter{Stack: req.Stack.Name})
	observeErr = executionError(ctx, observeErr)
	if observeErr != nil {
		completion := Completion{
			Outcome: CompletionVerificationInterrupted, Diagnostic: observeErr,
			Verification: deployResult.Verification,
		}
		result.Status, result.ErrorCode = deploymentmodel.Interrupted, completion.ErrorCode()
		completeErr := c.complete(ctx, req.Stack.Name, attempt.ID, completion)
		c.record(req, *attempt, "failed")
		return result, errors.Join(observeErr, completeErr)
	}
	result.LiveServices = live
	result.ObservedAt = time.Now().UTC()
	stages.startCleanup(ctx, deployResult.VerificationPerformed)

	pruned, cleanupErr := c.pruner.Prune(ctx, pruner.PruneServicesRequest{
		Stack: req.Stack, Commit: req.Commit, Desired: req.Desired.Compose.Services, Live: live,
		PreservedServices: req.PreservedServices,
	})
	result.PrunedServices = pruned
	cleanupErr = executionError(ctx, cleanupErr)
	if cleanupErr != nil {
		completion := Completion{
			Outcome: CompletionCleanupFailed, Diagnostic: cleanupErr, ObservedAt: &result.ObservedAt,
			Verification: deployResult.Verification, VerificationPerformed: deployResult.VerificationPerformed,
		}
		result.Status, result.ErrorCode = deploymentmodel.Failed, completion.ErrorCode()
		completeErr := c.complete(ctx, req.Stack.Name, attempt.ID, completion)
		c.record(req, *attempt, "failed")
		return result, errors.Join(cleanupErr, completeErr)
	}

	return c.succeed(ctx, req, *attempt, deployResult.VerificationPerformed, result)
}

func (c *Controller) persistStage(
	ctx context.Context,
	attemptID string,
	next deploymentmodel.Phase,
	verificationStatus deploymentmodel.StageStatus,
) bool {
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stagePersistenceTimeout)
	defer cancel()
	if err := c.lifecycle.AdvanceStage(persistCtx, attemptID, next, verificationStatus); err != nil {
		slog.WarnContext(ctx, "persist deployment stage", slog.String("attempt_id", attemptID),
			slog.String("phase", string(next)), slog.Any("err", err))
		return false
	}
	return true
}

type attemptStages struct {
	controller            *Controller
	attemptID             string
	verificationStarted   bool
	verificationPersisted bool
}

func (s *attemptStages) startVerification(ctx context.Context) {
	s.verificationStarted = true
	s.verificationPersisted = s.controller.persistStage(
		ctx, s.attemptID, deploymentmodel.PhaseVerification, deploymentmodel.StagePending,
	)
}

func (s *attemptStages) afterDeploy(ctx context.Context) {
	if !s.verificationStarted {
		s.startVerification(ctx)
	}
}

func (s *attemptStages) startCleanup(ctx context.Context, verificationPerformed bool) {
	if !s.verificationPersisted {
		s.startVerification(ctx)
	}
	if !s.verificationPersisted {
		return
	}
	status := deploymentmodel.StageSkipped
	if verificationPerformed {
		status = deploymentmodel.StageSucceeded
	}
	s.controller.persistStage(ctx, s.attemptID, deploymentmodel.PhaseCleanup, status)
}

// succeed completes a successful Attempt and reports the receipts of its desired state.
func (c *Controller) succeed(
	ctx context.Context,
	req ExecuteRequest,
	attempt deploymentmodel.Attempt,
	verificationPerformed bool,
	result ExecuteResult,
) (ExecuteResult, error) {
	completion := Completion{
		Outcome: CompletionSucceeded, ObservedAt: &result.ObservedAt,
		VerificationPerformed: verificationPerformed,
	}
	result.Status, result.AppliedRevisions = deploymentmodel.Succeeded, attempt.ServiceRevisions
	if err := c.complete(ctx, req.Stack.Name, attempt.ID, completion); err != nil {
		return result, err
	}
	c.record(req, attempt, "success")
	result.AppliedRevisions = c.successRevisions(ctx, req.Stack.Name, attempt)
	return result, nil
}

// successRevisions includes receipts from earlier executions of the same snapshot.
func (c *Controller) successRevisions(
	ctx context.Context, stack string, attempt deploymentmodel.Attempt,
) map[string]deploymentmodel.ServiceRevision {
	latest, snapshot, err := c.lifecycle.store.Latest(ctx, stack)
	if err != nil {
		slog.ErrorContext(ctx, "load latest deployment for successful service revisions", "stack", stack, "err", err)
		return attempt.ServiceRevisions
	}
	if latest.ID != attempt.DeploymentID {
		return attempt.ServiceRevisions
	}
	revisions, err := c.lifecycle.appliedRevisions(ctx, latest, snapshot, nil)
	if err != nil {
		slog.ErrorContext(ctx, "load successful service revisions", "stack", stack, "err", err)
		return attempt.ServiceRevisions
	}
	return revisions
}

// executionError rejects late success without replacing an earlier, classified stage failure.
func executionError(ctx context.Context, err error) error {
	if err != nil {
		return err
	}
	return ctx.Err()
}

func (c *Controller) unchangedResult(ctx context.Context, req ExecuteRequest) (ExecuteResult, error) {
	latest, desired, err := c.lifecycle.store.Latest(ctx, req.Stack.Name)
	if err != nil && !errors.Is(err, deploymentstore.ErrNotFound) {
		return ExecuteResult{}, err
	}
	result := ExecuteResult{Status: latest.Status, ErrorCode: latest.ErrorCode}
	result.AppliedRevisions, err = c.lifecycle.appliedRevisions(ctx, latest, desired, nil)
	if err != nil {
		return result, err
	}
	result.RetryDeferred = latest.Status == deploymentmodel.Failed || latest.Status == deploymentmodel.Interrupted
	if result.RetryDeferred {
		result.UnresolvedServices = deferredServices(latest, req.Desired)
	}
	if latest.Status == deploymentmodel.Succeeded {
		// Share this observation with GitOps instead of making a second service-list request.
		result.LiveServices, err = c.services.ListServices(ctx, swarm.ListServicesFilter{Stack: req.Stack.Name})
		if err != nil {
			return result, fmt.Errorf("%w: list stack services: %w", ErrRegistryAuthRefresh, err)
		}
		result.ObservedAt = time.Now().UTC()
		err = c.deployer.RefreshRegistryAuth(ctx, deployer.StackRequest{
			StackName: req.Stack.Name, SourceComposePath: req.Desired.Path, Desired: req.Desired.Compose,
			PreservedServices: req.PreservedServices, LiveServices: result.LiveServices,
		})
		if err != nil {
			return result, fmt.Errorf("%w: %w", ErrRegistryAuthRefresh, err)
		}
	}
	return result, nil
}

// ExecuteService runs one synchronous service remediation through the owned Deployer.
func (c *Controller) ExecuteService(ctx context.Context, req ExecuteServiceRequest) (deployer.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, deploymentExecutionTimeout)
	defer cancel()

	result, err := c.deployer.DeployService(ctx, deployer.ServiceRequest{
		VerifyOnly:        req.VerifyOnly,
		StackName:         req.StackName,
		SourceComposePath: req.SourceComposePath,
		ServiceName:       req.ServiceName,
		Desired:           req.Desired,
	})
	return result, executionError(ctx, err)
}

// Recover interrupts Attempts that were still running when the previous process stopped.
func (c *Controller) Recover(ctx context.Context) error { return c.lifecycle.InterruptRunning(ctx) }

func (c *Controller) complete(
	ctx context.Context,
	stack string,
	attemptID string,
	completion Completion,
) error {
	// Completion must survive execution cancellation, including cancellation during the transaction.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), completionPersistenceTimeout)
	defer cancel()
	err := c.lifecycle.Complete(persistCtx, attemptID, completion)
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	if err != nil {
		c.pending[stack] = pendingCompletion{attemptID: attemptID, completion: completion}
		return err
	}
	delete(c.pending, stack)
	return nil
}

func (c *Controller) recoverPending(ctx context.Context, stack string) error {
	c.pendingMu.Lock()
	pending, ok := c.pending[stack]
	c.pendingMu.Unlock()
	if !ok {
		return nil
	}
	err := c.lifecycle.Complete(ctx, pending.attemptID, pending.completion)
	if err == nil {
		c.pendingMu.Lock()
		delete(c.pending, stack)
		c.pendingMu.Unlock()
		return nil
	}
	if !errors.Is(err, deploymentstore.ErrNotRunning) {
		return err
	}
	actual, inspectErr := c.lifecycle.Inspect(ctx, pending.attemptID)
	if inspectErr != nil {
		return fmt.Errorf("inspect deployment completion conflict: %w", inspectErr)
	}
	if actual.Stack != stack {
		return fmt.Errorf("deployment completion conflict stack mismatch: expected %s, actual %s", stack, actual.Stack)
	}
	if actual.Status == deploymentmodel.Running {
		return fmt.Errorf("completion returned not running but attempt %s is running: %w", pending.attemptID, err)
	}
	slog.WarnContext(ctx, "deployment completion lifecycle conflict",
		slog.String("attempt_id", pending.attemptID), slog.String("stack", stack),
		slog.String("actual_status", string(actual.Status)))
	c.pendingMu.Lock()
	delete(c.pending, stack)
	c.pendingMu.Unlock()
	return nil
}

func (c *Controller) persistInitJobs(ctx context.Context, attemptID string, results []deployer.InitJobResult) {
	// Diagnostic persistence shares one short budget regardless of the number of jobs.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), initJobPersistenceTimeout)
	defer cancel()
	for index, result := range results {
		if persistCtx.Err() != nil {
			return
		}
		err := c.lifecycle.SaveInitJobExecution(persistCtx, deploymentmodel.InitJobExecution{
			AttemptID: attemptID, Ordinal: index + 1, ServiceName: result.ServiceName, JobName: result.JobName,
			Status: deploymentmodel.InitJobStatus(result.Status), StartedAt: result.StartedAt,
			FinishedAt: result.FinishedAt, Logs: result.Logs, LogsAvailable: result.LogsAvailable,
			LogsTruncated: result.LogsTruncated,
		})
		if err != nil {
			slog.WarnContext(ctx, "persist init job execution", slog.String("attempt_id", attemptID),
				slog.String("service_name", result.ServiceName), slog.String("job_name", result.JobName),
				slog.Any("err", err))
		}
	}
}

// record reports metrics for the services the persisted Attempt actually executed.
func (c *Controller) record(req ExecuteRequest, attempt deploymentmodel.Attempt, status string) {
	for _, service := range attempt.Services(req.Desired) {
		c.metrics.RecordDeploy(req.Stack.Name, service.Name, status)
	}
}

func classifyExecutionFailure(err error) Completion {
	if deployer.ConvergenceFailed(err) {
		if errors.Is(err, waiter.ErrConvergenceFailed) {
			return Completion{Outcome: CompletionConvergenceFailed, Diagnostic: err}
		}
		return Completion{Outcome: CompletionVerificationInterrupted, Diagnostic: err}
	}
	if deployer.InitJobsFailed(err) {
		diagnostic, _ := withInitJobLogs(err)
		return Completion{Outcome: CompletionInitJobFailed, Diagnostic: diagnostic}
	}
	return Completion{Outcome: CompletionApplyFailed, Diagnostic: err}
}

func completionStatus(completion Completion) deploymentmodel.Status {
	if completion.Outcome == CompletionVerificationInterrupted || completion.Outcome == CompletionProcessInterrupted {
		return deploymentmodel.Interrupted
	}
	return deploymentmodel.Failed
}

func withInitJobLogs(err error) (error, bool) {
	var logged interface{ Logs() []string }
	if !errors.As(err, &logged) {
		return err, false
	}
	lines := faults.DiagnosticLogLines(logged.Logs(), faults.MaxDiagnosticLogLines, faults.MaxDiagnosticLogBytes)
	if len(lines) == 0 {
		return err, true
	}
	return fmt.Errorf("%w\ninit job logs:\n%s", err, strings.Join(lines, "\n")), true
}

func (c *Controller) stackOptions(
	ctx context.Context, attempt deploymentmodel.Attempt,
) (deployer.StackOptions, error) {
	current, err := c.lifecycle.store.Get(ctx, attempt.DeploymentID)
	if err != nil {
		return deployer.StackOptions{}, err
	}
	if attempt.Number == 1 && len(current.Verification.UnresolvedServices) == 0 {
		return deployer.StackOptions{}, nil
	}
	return deployer.StackOptions{
		RetryFailedUpdates: attempt.Number > 1,
		UnresolvedServices: slices.DeleteFunc(slices.Clone(current.Verification.UnresolvedServices), func(name string) bool {
			return !attempt.Targets(name)
		}),
		UpdateGenerations: current.Verification.Generations,
	}, nil
}

func deferredServices(latest deploymentmodel.Deployment, desired compose.File) []string {
	if latest.Phase == deploymentmodel.PhaseApply {
		// Single-service remediation must not bypass pre-apply checks such as Init Jobs.
		if len(latest.Attempts) > 0 {
			return latest.Attempts[0].Services(desired).Names()
		}
		return desiredServiceNames(desired)
	}
	return unresolvedServices(latest, desired)
}
