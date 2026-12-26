package waiter

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/services"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

const startupFailureBudget = 30 * time.Second

// ErrRepeatedTaskFailures permits a later Attempt after repeated task failures
// exhaust the startup budget, provided no terminal Swarm failure was also observed.
var ErrRepeatedTaskFailures = errors.New("repeated task failures exhausted startup budget")

type startupObservation struct {
	cutoff time.Time
	tasks  map[string]services.ServiceTaskObservation
}

type startupFailureStreak struct {
	since    time.Time
	lastID   string
	created  time.Time
	repeated bool
}

type serviceStartupFailures struct {
	serviceID string
	spec      dockerswarm.ServiceSpec
	cutoff    time.Time
	instances map[string]startupFailureStreak
}

func (s *waitState) observeStartupFailures(
	service swarm.StackService, progress ServiceProgress, now time.Time,
) (ServiceProgress, []swarm.ServiceTask) {
	observation := progress.startup
	progress.startup = nil
	if progress.taskLookupFailed {
		return progress, nil // A failed lookup is not evidence.
	}
	if observation == nil {
		if progress.State != ServicePending {
			delete(s.startupFailures, progress.Name)
		}
		return progress, nil
	}
	if progress.State != ServicePending && progress.State != ServiceReady {
		delete(s.startupFailures, progress.Name)
		return progress, nil
	}
	if s.startupFailures == nil {
		s.startupFailures = make(map[string]*serviceStartupFailures)
	}
	failures := s.startupFailures[progress.Name]
	if failures == nil || failures.serviceID != service.ID || !failures.cutoff.Equal(observation.cutoff) ||
		!reflect.DeepEqual(failures.spec, service.ServiceSpec) {
		failures = &serviceStartupFailures{
			serviceID: service.ID, spec: service.ServiceSpec, cutoff: observation.cutoff,
			instances: make(map[string]startupFailureStreak),
		}
		s.startupFailures[progress.Name] = failures
	}
	if progress.State == ServiceReady {
		for instance, tasks := range observation.tasks {
			failures.observeRecovery(instance, tasks.LastStarted)
		}
		return progress, nil
	}
	var exhausted []swarm.ServiceTask
	for _, instance := range slices.Sorted(maps.Keys(observation.tasks)) {
		tasks := observation.tasks[instance]
		if failures.observe(instance, tasks, now) {
			exhausted = append(exhausted, tasks.LastFailure)
		}
	}
	return progress, exhausted
}

func (s *serviceStartupFailures) observeRecovery(instance string, started swarm.ServiceTask) {
	if started.ID == "" {
		return
	}
	streak := s.instances[instance]
	if started.CreatedAt.Before(streak.created) {
		return
	}
	s.instances[instance] = startupFailureStreak{lastID: started.ID, created: started.CreatedAt}
}

func (p *ServiceProgress) failStartupTasks(tasks []swarm.ServiceTask) {
	p.failTask(tasks[0], "repeated task failures without startup progress for "+startupFailureBudget.String())
	p.startupBudgetExceeded = true
	for _, task := range tasks[1:] {
		fault := task.Fault()
		if fault != nil && !slices.ContainsFunc(p.pendingTaskFaults, func(current faults.Coded) bool {
			return current.FaultCode() == fault.FaultCode() && current.FaultSummary() == fault.FaultSummary()
		}) {
			p.pendingTaskFaults = append(p.pendingTaskFaults, fault)
		}
	}
}

func (s *serviceStartupFailures) observe(instance string, tasks services.ServiceTaskObservation, now time.Time) bool {
	streak := s.instances[instance]
	started, failed := tasks.LastStarted, tasks.LastFailure
	// Keep the newest known creation boundary even after recovery, so trimmed or
	// out-of-order task histories cannot resurrect older failures.
	if started.ID != "" && !started.CreatedAt.Before(streak.created) &&
		(started.ID != streak.lastID || !streak.since.IsZero()) {
		streak = startupFailureStreak{lastID: started.ID, created: started.CreatedAt}
	}
	if failed.ID == "" || (started.ID != "" && !failed.CreatedAt.After(started.CreatedAt)) {
		if streak.lastID != "" {
			s.instances[instance] = streak
		}
		return false
	}
	fresh := streak.lastID == "" || (failed.ID != streak.lastID && failed.CreatedAt.After(streak.created)) ||
		(streak.since.IsZero() && failed.ID == streak.lastID)
	if fresh {
		if streak.since.IsZero() {
			streak.since = now
		} else {
			streak.repeated = true
		}
		streak.lastID, streak.created = failed.ID, failed.CreatedAt
		s.instances[instance] = streak
	}
	// A replacement may already be preparing. Only a new failure, not the age
	// of an unchanged failure behind that replacement, can stop that attempt.
	if failed.ID != streak.lastID {
		return false
	}
	return streak.repeated && now.Sub(streak.since) >= startupFailureBudget && (fresh || failed.ID == tasks.Latest.ID)
}
