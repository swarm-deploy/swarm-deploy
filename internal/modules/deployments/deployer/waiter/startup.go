package waiter

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

const startupFailureBudget = 30 * time.Second

// ErrRepeatedTaskFailures permits a later Attempt after repeated task failures
// exhaust the startup budget, provided no terminal Swarm failure was also observed.
var ErrRepeatedTaskFailures = errors.New("repeated task failures exhausted startup budget")

type startupObservation struct {
	cutoff time.Time
	tasks  map[string]swarm.ServiceTask
}

type startupFailureStreak struct {
	since    time.Time
	lastID   string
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
) ServiceProgress {
	if progress.taskLookupFailed {
		return progress // Missing evidence neither resets nor exhausts a failure streak.
	}
	observation := progress.startup
	progress.startup = nil
	if progress.State != ServicePending || observation == nil {
		delete(s.startupFailures, progress.Name)
		return progress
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
	for _, instance := range slices.Sorted(maps.Keys(observation.tasks)) {
		task := observation.tasks[instance]
		if failures.observe(instance, task, now) {
			progress.failTask(task, "repeated task failures without startup progress for "+startupFailureBudget.String())
			progress.startupBudgetExceeded = true
			return progress
		}
	}
	return progress
}

func (s *serviceStartupFailures) observe(instance string, task swarm.ServiceTask, now time.Time) bool {
	if task.CurrentState == swarm.TaskStateRunning || task.CurrentState == swarm.TaskStateComplete {
		delete(s.instances, instance)
		return false
	}
	if task.ID == "" || (task.CurrentState != swarm.TaskStateFailed &&
		task.CurrentState != swarm.TaskStateRejected && task.CurrentState != swarm.TaskStateOrphaned) {
		// Replacements and gaps retain the streak, but preparing a new task is
		// not itself failure evidence, even after the budget has elapsed.
		return false
	}
	streak, exists := s.instances[instance]
	if !exists {
		streak.since = now
	} else if streak.lastID != task.ID {
		streak.repeated = true
	}
	streak.lastID = task.ID
	s.instances[instance] = streak
	return streak.repeated && now.Sub(streak.since) >= startupFailureBudget
}

func (s *waitState) startupBudgetExceeded() bool {
	for _, progress := range s.last {
		if progress.startupBudgetExceeded {
			return true
		}
	}
	return false
}
