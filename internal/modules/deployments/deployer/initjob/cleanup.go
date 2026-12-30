package initjob

import (
	"context"
	"errors"
	"log/slog"

	"github.com/avast/retry-go/v5"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

func (r *InitJobRunner) enqueueDeleteTask(ctx context.Context, task initJobDeleteTask) {
	select {
	case r.deleteTasks <- task:
	default:
		slog.WarnContext(
			ctx,
			"[initjob] delete queue is full, running cleanup in fallback mode",
			slog.String("service_id", task.serviceID),
			slog.String("service", task.serviceName),
		)
		if err := r.removeServiceWithRetry(ctx, task); err != nil {
			// A cancelled/failed fallback must not lose the cleanup request.
			// The existing worker drains overflow after its current task.
			r.deleteMu.Lock()
			r.deleteOverflow = append(r.deleteOverflow, task)
			r.deleteMu.Unlock()
			// The channel may have emptied while fallback was running, so wake
			// the worker explicitly instead of relying on another incoming job.
			select {
			case r.deleteWake <- struct{}{}:
			default:
			}
		}
	}
}

// RunCleanup processes deletions until producers finish and both queues drain.
// Cancel ctx to stop retries and abandon remaining work at the shutdown deadline.
func (r *InitJobRunner) RunCleanup(ctx context.Context, producersDone <-chan struct{}) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-producersDone:
			// All producers have returned. This worker is the only remaining reader.
			r.drainOverflow(ctx)
			for ctx.Err() == nil && len(r.deleteTasks) > 0 {
				_ = r.removeServiceWithRetry(ctx, <-r.deleteTasks)
			}
			return
		case task := <-r.deleteTasks:
			_ = r.removeServiceWithRetry(ctx, task)
		case <-r.deleteWake:
		}
		r.drainOverflow(ctx)
	}
}

func (r *InitJobRunner) drainOverflow(ctx context.Context) {
	for ctx.Err() == nil {
		r.deleteMu.Lock()
		if len(r.deleteOverflow) == 0 {
			r.deleteMu.Unlock()
			return
		}
		task := r.deleteOverflow[0]
		r.deleteOverflow[0] = initJobDeleteTask{}
		r.deleteOverflow = r.deleteOverflow[1:]
		r.deleteMu.Unlock()
		_ = r.removeServiceWithRetry(ctx, task)
	}
}

func (r *InitJobRunner) removeServiceWithRetry(ctx context.Context, task initJobDeleteTask) error {
	err := retry.New(
		retry.Context(ctx),
		retry.Attempts(initJobDeleteRetryAttempts),
		retry.Delay(initJobDeleteRetryDelay),
		retry.LastErrorOnly(true),
	).Do(func() error {
		removeCtx, cancel := context.WithTimeout(ctx, initJobDeleteAttemptTimeout)
		defer cancel()

		removeErr := r.swarmService.Services.Remove(removeCtx, task.serviceID)
		if removeErr == nil || errors.Is(removeErr, swarm.ErrServiceNotFound) {
			return nil
		}
		return removeErr
	})
	if err == nil {
		return nil
	}

	slog.WarnContext(
		ctx,
		"[initjob] failed to remove job service",
		slog.String("service_id", task.serviceID),
		slog.String("service", task.serviceName),
		slog.Any("err", err),
	)
	return err
}
