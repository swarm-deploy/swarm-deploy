package swarm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm/consts"

	"github.com/avast/retry-go/v5"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/mount"
	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/docker/docker/client"
)

const (
	defaultServiceLogsLimit  = 200
	dockerLogFrameHeaderSize = 8
	dockerLogErrorMaxBytes   = 4 << 10
	serviceLogsMaxBytes      = 4 << 20
	serviceLogsMaxLineBytes  = 1 << 20

	stackNamespaceLabelKey = "com.docker.stack.namespace"
)

// ServiceManager manages stack service.
type serviceManager struct {
	dockerClient *client.Client
}

// newServiceManager creates service manager with provided docker API client.
func newServiceManager(dockerClient *client.Client) *serviceManager {
	return &serviceManager{
		dockerClient: dockerClient,
	}
}

// Inspect returns the complete Docker service, including its specification and version.
func (m *serviceManager) Inspect(ctx context.Context, serviceIDOrName string) (dockerswarm.Service, error) {
	service, _, err := m.dockerClient.ServiceInspectWithRaw(
		ctx, serviceIDOrName, dockerswarm.ServiceInspectOptions{},
	)
	if err != nil {
		if isNotFoundErr(err) {
			return dockerswarm.Service{}, fmt.Errorf("%w: %w", ErrServiceNotFound, err)
		}
		return dockerswarm.Service{}, fmt.Errorf("inspect service %s: %w", serviceIDOrName, classifyDockerError(err))
	}
	return service, nil
}

// Docker silently discards these settings on service writes before API 1.44.
func (m *serviceManager) checkServiceSecurity(ctx context.Context, spec dockerswarm.ServiceSpec) error {
	containerSpec := spec.TaskTemplate.ContainerSpec
	if containerSpec == nil || containerSpec.Privileges == nil {
		return nil
	}
	p := containerSpec.Privileges
	if !p.NoNewPrivileges && p.Seccomp == nil && p.AppArmor == nil {
		return nil
	}
	if err := m.dockerClient.NewVersionError(ctx, "1.44", "security_opt"); err != nil {
		return fmt.Errorf("%w for %s: %w", errServiceSecurityCheck, spec.Name, classifyDockerError(err))
	}
	return nil
}

// Create creates a Docker Swarm service and returns its identifier.
func (m *serviceManager) Create(
	ctx context.Context,
	spec dockerswarm.ServiceSpec,
	options dockerswarm.ServiceCreateOptions,
) (string, error) {
	if err := m.checkServiceSecurity(ctx, spec); err != nil {
		return "", err
	}
	response, err := m.dockerClient.ServiceCreate(ctx, spec, options)
	if err != nil {
		if isConflictErr(err) {
			return "", fmt.Errorf("create service %s: %w: %w", spec.Name, ErrServiceConflict, err)
		}
		return "", fmt.Errorf("create service %s: %w", spec.Name, classifyDockerError(err))
	}
	logServiceWarnings(ctx, spec.Name, response.Warnings)
	return response.ID, nil
}

// Update replaces a Docker Swarm service specification using optimistic versioning.
func (m *serviceManager) Update(
	ctx context.Context,
	serviceID string,
	version dockerswarm.Version,
	spec dockerswarm.ServiceSpec,
	options dockerswarm.ServiceUpdateOptions,
) error {
	if err := m.checkServiceSecurity(ctx, spec); err != nil {
		return err
	}
	response, err := m.dockerClient.ServiceUpdate(ctx, serviceID, version, spec, options)
	if err != nil {
		if isUpdateConflict(err) {
			return fmt.Errorf("update service %s: %w: %w", spec.Name, ErrServiceConflict, err)
		}
		if isNotFoundErr(err) {
			return fmt.Errorf("update service %s: %w: %w", spec.Name, ErrServiceNotFound, err)
		}
		return fmt.Errorf("update service %s: %w", spec.Name, classifyDockerError(err))
	}
	logServiceWarnings(ctx, spec.Name, response.Warnings)
	return nil
}

func logServiceWarnings(ctx context.Context, service string, warnings []string) {
	for _, warning := range warnings {
		slog.WarnContext(ctx, "Docker service warning", "service", service,
			"warning", faults.SafeDiagnostic(errors.New(warning)))
	}
}

// GetReplicas returns desired replicas count for a stack service.
func (m *serviceManager) GetReplicas(
	ctx context.Context,
	serviceRef ServiceReference,
) (uint64, error) {
	service, fullServiceName, err := m.inspect(ctx, serviceRef)
	if err != nil {
		return 0, err
	}
	if service.Spec.Mode.Replicated == nil {
		return 0, fmt.Errorf("service %s is not replicated mode", fullServiceName)
	}
	if service.Spec.Mode.Replicated.Replicas == nil {
		return 0, nil
	}

	return *service.Spec.Mode.Replicated.Replicas, nil
}

// ListServices returns Docker Swarm services matching the provided filter.
func (m *serviceManager) ListServices(ctx context.Context, filter ListServicesFilter) ([]StackService, error) {
	var serviceIDs map[string]struct{}
	if len(filter.NodeIDs) > 0 {
		var err error
		serviceIDs, err = m.serviceIDsForNodes(ctx, filter.NodeIDs)
		if err != nil {
			return nil, err
		}
		if len(serviceIDs) == 0 {
			return []StackService{}, nil
		}
	}
	dockerFilters := filters.NewArgs()
	if filter.Stack != "" {
		dockerFilters.Add("label", stackNamespaceLabelKey+"="+filter.Stack)
	}

	services, err := m.dockerClient.ServiceList(ctx, dockerswarm.ServiceListOptions{
		Filters: dockerFilters,
		Status:  true,
	})
	if err != nil {
		if filter.Stack != "" {
			return nil, fmt.Errorf("list services for stack %s: %w", filter.Stack, classifyDockerError(err))
		}

		return nil, fmt.Errorf("list services: %w", classifyDockerError(err))
	}

	mapped := make([]StackService, 0, len(services))
	for _, service := range services {
		_, present := serviceIDs[service.ID]
		if serviceIDs != nil && !present {
			continue
		}
		fullName := service.Spec.Name
		stackName := service.Spec.Labels[stackNamespaceLabelKey]

		mode, replicas := resolveServiceDeployMode(service.Spec.Mode)
		replicasPtr := (*uint64)(nil)
		if mode == consts.ServiceModeReplicated {
			replicasCopy := replicas
			replicasPtr = &replicasCopy
		}

		image := ""
		if service.Spec.TaskTemplate.ContainerSpec != nil {
			image = service.Spec.TaskTemplate.ContainerSpec.Image
		}

		runningTasks := uint64(0)
		desiredTasks := uint64(0)
		completedTasks := uint64(0)
		if service.ServiceStatus != nil {
			runningTasks = service.ServiceStatus.RunningTasks
			desiredTasks = service.ServiceStatus.DesiredTasks
			completedTasks = service.ServiceStatus.CompletedTasks
		}

		mapped = append(mapped, StackService{
			CompletedTasks: completedTasks, JobStatus: service.JobStatus,
			ID:             service.ID,
			Name:           stackServiceNameFromFullName(stackName, fullName),
			Stack:          stackName,
			FullName:       fullName,
			Image:          image,
			Mode:           mode,
			Replicas:       replicasPtr,
			RunningTasks:   runningTasks,
			DesiredTasks:   desiredTasks,
			CreatedAt:      service.CreatedAt,
			UpdatedAt:      service.UpdatedAt,
			UpdateStatus:   toServiceUpdateStatus(service.UpdateStatus),
			ServiceSpec:    service.Spec,
			PublishedPorts: service.Endpoint.Ports,
			PreviousSpec:   service.PreviousSpec,
			Labels:         cloneStringMap(service.Spec.Labels),
		})
	}

	sort.Slice(mapped, func(i, j int) bool {
		return mapped[i].FullName < mapped[j].FullName
	})

	return mapped, nil
}

func (m *serviceManager) serviceIDsForNodes(ctx context.Context, nodeIDs []string) (map[string]struct{}, error) {
	taskFilters := filters.NewArgs()
	for _, nodeID := range nodeIDs {
		taskFilters.Add("node", nodeID)
	}
	tasks, err := m.dockerClient.TaskList(ctx, dockerswarm.TaskListOptions{Filters: taskFilters})
	if err != nil {
		return nil, fmt.Errorf("list tasks for nodes: %w", classifyDockerError(err))
	}
	serviceIDs := make(map[string]struct{}, len(tasks))
	for _, task := range tasks {
		serviceIDs[task.ServiceID] = struct{}{}
	}
	return serviceIDs, nil
}

// Remove deletes service by Docker service identifier or full service name.
func (m *serviceManager) Remove(ctx context.Context, serviceIDOrName string) error {
	err := m.dockerClient.ServiceRemove(ctx, serviceIDOrName)
	if err != nil {
		if isNotFoundErr(err) {
			return fmt.Errorf("%w: %w", ErrServiceNotFound, err)
		}

		return fmt.Errorf("remove service %s: %w", serviceIDOrName, classifyDockerError(err))
	}

	return nil
}

// Scale sets desired replicas count for a stack service.
func (m *serviceManager) Scale(
	ctx context.Context,
	serviceRef ServiceReference,
	replicas uint64,
) error {
	service, _, err := m.inspect(ctx, serviceRef)
	if err != nil {
		return err
	}
	_, err = m.scale(ctx, service, replicas)
	return err
}

// ScaleByID scales a live service by Docker ID, including standalone services.
func (m *serviceManager) ScaleByID(ctx context.Context, serviceID string, replicas uint64) (ServiceScaleResult, error) {
	service, _, err := m.inspectService(ctx, serviceID)
	if err != nil {
		return ServiceScaleResult{}, err
	}
	return m.scale(ctx, service, replicas)
}

func (m *serviceManager) scale(
	ctx context.Context,
	service dockerswarm.Service,
	replicas uint64,
) (ServiceScaleResult, error) {
	mode := service.Spec.Mode
	if mode.Replicated == nil || mode.Global != nil || mode.ReplicatedJob != nil || mode.GlobalJob != nil {
		return ServiceScaleResult{}, ErrServiceModeUnsupported
	}

	result := ServiceScaleResult{Stack: service.Spec.Labels[stackNamespaceLabelKey]}
	result.Service = stackServiceNameFromFullName(result.Stack, service.Spec.Name)
	if mode.Replicated.Replicas != nil {
		result.PreviousReplicas = *mode.Replicated.Replicas
	}
	if result.PreviousReplicas == replicas {
		return result, nil
	}

	spec := service.Spec
	replicated := *mode.Replicated
	replicated.Replicas = &replicas
	spec.Mode.Replicated = &replicated

	if err := m.checkServiceSecurity(ctx, spec); err != nil {
		return ServiceScaleResult{}, err
	}
	_, err := m.dockerClient.ServiceUpdate(ctx, service.ID, service.Version, spec, dockerswarm.ServiceUpdateOptions{})
	if err != nil {
		switch {
		case isNotFoundErr(err):
			return ServiceScaleResult{}, fmt.Errorf("%w: %w", ErrServiceNotFound, err)
		case isUpdateConflict(err):
			return ServiceScaleResult{}, fmt.Errorf("%w: %w", ErrServiceUpdateConflict, err)
		default:
			return ServiceScaleResult{}, fmt.Errorf("update service %s replicas to %d: %w",
				service.ID, replicas, classifyDockerError(err))
		}
	}

	return result, nil
}

const (
	restartServiceRetryAttempts  = 3
	restartServiceRetryDelay     = 250 * time.Millisecond
	restartServiceRestoreTimeout = 10 * time.Second
)

// Restart restarts a referenced service by scaling replicas to zero and restoring previous count.
func (m *serviceManager) Restart(
	ctx context.Context,
	serviceRef ServiceReference,
) (uint64, error) {
	return m.restart(ctx, serviceRef, restartServiceRetryDelay)
}

// RerunJob starts a new iteration of a replicated job.
func (m *serviceManager) RerunJob(ctx context.Context, serviceRef ServiceReference) error {
	service, _, err := m.inspect(ctx, serviceRef)
	if err != nil {
		return fmt.Errorf("inspect job service: %w", err)
	}
	mode := service.Spec.Mode
	if mode.ReplicatedJob == nil || mode.Replicated != nil || mode.Global != nil || mode.GlobalJob != nil {
		return ErrServiceModeUnsupported
	}

	spec := service.Spec
	spec.TaskTemplate.ForceUpdate++
	if err = m.Update(ctx, service.ID, service.Version, spec, dockerswarm.ServiceUpdateOptions{}); err != nil {
		return fmt.Errorf("rerun job service: %w", err)
	}
	return nil
}

func (m *serviceManager) restart(
	ctx context.Context,
	serviceRef ServiceReference,
	restoreDelay time.Duration,
) (uint64, error) {
	service, _, err := m.inspect(ctx, serviceRef)
	if err != nil {
		return 0, fmt.Errorf("inspect service replicas: %w", err)
	}
	mode := service.Spec.Mode
	if mode.Replicated == nil || mode.Global != nil || mode.ReplicatedJob != nil || mode.GlobalJob != nil {
		return 0, ErrServiceModeUnsupported
	}
	var currentReplicas uint64
	if mode.Replicated.Replicas != nil {
		currentReplicas = *mode.Replicated.Replicas
	}
	if currentReplicas == 0 {
		return 0, ErrServiceZeroReplicas
	}
	_, err = m.scale(ctx, service, 0)
	if err != nil {
		return 0, fmt.Errorf("scale service replicas to 0: %w", err)
	}

	// Restore only the spec we stopped; never overwrite a concurrent service change.
	expectedSpec := service.Spec
	replicated := *mode.Replicated
	zero := uint64(0)
	replicated.Replicas = &zero
	expectedSpec.Mode.Replicated = &replicated
	// Complete the bounded restoration even if the caller disconnects after the stop.
	restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restartServiceRestoreTimeout)
	defer cancel()

	err = retry.New(
		retry.Context(restoreCtx),
		retry.Attempts(restartServiceRetryAttempts),
		retry.Delay(restoreDelay),
		retry.LastErrorOnly(true),
		retry.RetryIf(func(err error) bool {
			return retry.IsRecoverable(err) && !ServiceUpdateRejected(err)
		}),
	).Do(func() error {
		current, _, inspectErr := m.inspect(restoreCtx, serviceRef)
		if inspectErr != nil {
			return inspectErr
		}
		if current.ID != service.ID || !reflect.DeepEqual(current.Spec, expectedSpec) {
			return retry.Unrecoverable(ErrServiceUpdateConflict)
		}
		_, scaleErr := m.scale(restoreCtx, current, currentReplicas)
		return scaleErr
	})
	if err != nil {
		return 0, fmt.Errorf("%w to %d: %w", ErrServiceReplicaRestore, currentReplicas, err)
	}

	return currentReplicas, nil
}

// GetStatus returns compact status snapshot for a stack service.
func (m *serviceManager) GetStatus(ctx context.Context, serviceRef ServiceReference) (ServiceStatus, error) {
	service, _, err := m.inspect(ctx, serviceRef)
	if err != nil {
		return ServiceStatus{}, err
	}

	status := ServiceStatus{
		ID: service.ID, FullName: service.Spec.Name,
		Stack:   serviceRef.StackName(),
		Service: serviceRef.ServiceName(),
		Spec:    ProjectServiceSpec(service.Spec),
	}

	containerSpec := service.Spec.TaskTemplate.ContainerSpec
	if containerSpec != nil {
		status.ContainerLabels = cloneStringMap(containerSpec.Labels)
		status.ContainerEnv = containerSpec.Env
		status.ContainerConfigs = status.Spec.Configs
	}

	return status, nil
}

// ListTasks returns tasks for a Docker service identifier or full service name.
func (m *serviceManager) ListTasks(ctx context.Context, serviceIDOrName string) ([]ServiceTask, error) {
	tasks, err := m.dockerClient.TaskList(ctx, dockerswarm.TaskListOptions{
		Filters: filters.NewArgs(filters.Arg("service", serviceIDOrName)),
	})
	if err != nil {
		if isNotFoundErr(err) {
			return nil, fmt.Errorf("%w: %w", ErrServiceNotFound, err)
		}

		return nil, fmt.Errorf("list tasks for service %s: %w", serviceIDOrName, classifyDockerError(err))
	}

	nodes, nodesObserved, err := m.taskNodes(ctx, tasks)
	if err != nil {
		return nil, fmt.Errorf("list nodes for service %s tasks: %w", serviceIDOrName, err)
	}
	out := make([]ServiceTask, 0, len(tasks))
	for _, task := range tasks {
		mapped := ServiceTask{
			ID:            task.ID,
			Node:          task.NodeID,
			NodeInfo:      nodes[task.NodeID],
			NodeInfoKnown: nodesObserved,
			Slot:          task.Slot,
			JobIteration:  task.JobIteration,
			DesiredState:  TaskState(task.DesiredState),
			CreatedAt:     task.CreatedAt,
			UpdatedAt:     task.UpdatedAt,
			CurrentState:  TaskState(task.Status.State),
			Error:         task.Status.Err,
			Message:       task.Status.Message,
			Spec:          NewTaskSpec(task.Spec),
		}
		if task.Status.ContainerStatus != nil {
			exitCode := task.Status.ContainerStatus.ExitCode
			mapped.ContainerID = task.Status.ContainerStatus.ContainerID
			mapped.ExitCode = &exitCode
		}
		out = append(out, mapped)
	}

	return out, nil
}

func (m *serviceManager) taskNodes(
	ctx context.Context, tasks []dockerswarm.Task,
) (map[string]*Node, bool, error) {
	needsNodes := false
	for _, task := range tasks {
		policy := task.Spec.RestartPolicy
		if policy == nil || (policy.Condition != dockerswarm.RestartPolicyConditionNone &&
			(policy.MaxAttempts == nil || *policy.MaxAttempts == 0)) {
			continue
		}
		if task.Slot == 0 && task.JobIteration == nil && task.NodeID != "" &&
			(task.Status.State == dockerswarm.TaskStateFailed || task.Status.State == dockerswarm.TaskStateRejected) {
			needsNodes = true
			break
		}
	}
	byID := make(map[string]*Node)
	if !needsNodes {
		return byID, false, nil
	}
	nodes, err := newNodeManager(m.dockerClient).List(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, node := range nodes {
		byID[node.ID] = &node
	}
	return byID, true, nil
}

// GetTask returns compact runtime details for a Docker task identifier.
func (m *serviceManager) GetTask(ctx context.Context, taskID string) (ServiceTaskDetails, error) {
	task, _, err := m.dockerClient.TaskInspectWithRaw(ctx, taskID)
	if err != nil {
		if isNotFoundErr(err) {
			return ServiceTaskDetails{}, fmt.Errorf("%w: %w", ErrTaskNotFound, err)
		}

		return ServiceTaskDetails{}, fmt.Errorf("inspect task %s: %w", taskID, classifyDockerError(err))
	}

	details := ServiceTaskDetails{
		Name:         task.Name,
		ID:           task.ID,
		ServiceID:    task.ServiceID,
		NodeID:       task.NodeID,
		Slot:         task.Slot,
		DesiredState: TaskState(task.DesiredState),
		CurrentState: TaskState(task.Status.State),
		Error:        task.Status.Err,
		CreatedAt:    task.CreatedAt,
		UpdatedAt:    task.UpdatedAt,
	}
	if task.Status.ContainerStatus != nil {
		exitCode := task.Status.ContainerStatus.ExitCode
		details.ContainerID = task.Status.ContainerStatus.ContainerID
		details.ExitCode = &exitCode
	}
	if task.Spec.ContainerSpec != nil {
		details.Image = task.Spec.ContainerSpec.Image
		details.Environment = append([]string(nil), task.Spec.ContainerSpec.Env...)
	}
	if task.Spec.Resources != nil {
		details.Reservations = toTaskReservations(task.Spec.Resources.Reservations)
		details.Limits = toTaskLimits(task.Spec.Resources.Limits)
	}

	return details, nil
}

func toTaskReservations(resources *dockerswarm.Resources) *TaskResources {
	if resources == nil {
		return nil
	}

	return &TaskResources{
		NanoCPUs:    resources.NanoCPUs,
		MemoryBytes: resources.MemoryBytes,
	}
}

func toTaskLimits(resources *dockerswarm.Limit) *TaskResources {
	if resources == nil {
		return nil
	}

	return &TaskResources{
		NanoCPUs:    resources.NanoCPUs,
		MemoryBytes: resources.MemoryBytes,
	}
}

// Get returns full compact service projection for a stack service.
func (m *serviceManager) Get(ctx context.Context, serviceRef ServiceReference) (Service, error) {
	service, _, err := m.inspect(ctx, serviceRef)
	if err != nil {
		return Service{}, err
	}

	return Service{
		ID:           service.ID,
		CreatedAt:    service.CreatedAt,
		UpdatedAt:    service.UpdatedAt,
		Secrets:      toServiceSecrets(service.Spec.TaskTemplate.ContainerSpec),
		Spec:         ProjectServiceSpec(service.Spec),
		PreviousSpec: toPreviousServiceSpec(service.PreviousSpec),
		UpdateStatus: toServiceUpdateStatus(service.UpdateStatus),
	}, nil
}

// Logs returns recent logs for a stack service.
func (m *serviceManager) Logs(
	ctx context.Context,
	serviceRef ServiceReference,
	options ServiceLogsOptions,
) (ServiceLogsResult, error) {
	fullServiceName := serviceRef.Name()

	reader, err := m.dockerClient.ServiceLogs(ctx, fullServiceName, buildDockerServiceLogsOptions(options))
	if err != nil {
		if isNotFoundErr(err) {
			return ServiceLogsResult{}, fmt.Errorf("%w: %w", ErrServiceNotFound, err)
		}

		return ServiceLogsResult{}, fmt.Errorf("read logs for service %s: %w", fullServiceName, classifyDockerError(err))
	}
	defer reader.Close()

	result, err := readServiceLogLines(reader, serviceLogsMaxBytes, serviceLogsMaxLineBytes)
	if err != nil {
		return ServiceLogsResult{}, fmt.Errorf(
			"read logs stream for service %s: %w",
			fullServiceName,
			classifyDockerError(err),
		)
	}
	result.Lines, err = latestServiceLogLines(result.Lines, options.Limit)
	if err != nil {
		return ServiceLogsResult{}, err
	}

	return result, nil
}

// TaskLogs streams normalized logs for a Docker Swarm task.
func (m *serviceManager) TaskLogs(
	ctx context.Context,
	taskID string,
	options TaskLogsOptions,
) (<-chan LogEntry, <-chan error, error) {
	reader, err := m.dockerClient.TaskLogs(ctx, taskID, buildDockerTaskLogsOptions(options))
	if err != nil {
		if isNotFoundErr(err) {
			return nil, nil, fmt.Errorf("%w: %w", ErrTaskNotFound, err)
		}

		return nil, nil, fmt.Errorf("read logs for task %s: %w", taskID, classifyDockerError(err))
	}

	entries := make(chan LogEntry)
	errs := make(chan error, 1)

	go func() {
		defer close(entries)
		defer close(errs)
		defer reader.Close()

		if readErr := readDockerLogEntries(ctx, reader, entries); readErr != nil {
			errs <- fmt.Errorf("read task %s logs stream: %w", taskID, classifyDockerError(readErr))
		}
	}()

	return entries, errs, nil
}

func buildDockerServiceLogsOptions(options ServiceLogsOptions) container.LogsOptions {
	limit := options.Limit
	if limit <= 0 {
		limit = defaultServiceLogsLimit
	}

	logsOptions := container.LogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Timestamps: true,
		Tail:       strconv.Itoa(limit),
	}

	if options.Since != nil {
		logsOptions.Since = options.Since.UTC().Format(time.RFC3339Nano)
	}
	if options.Until != nil {
		logsOptions.Until = options.Until.UTC().Format(time.RFC3339Nano)
	}

	return logsOptions
}

func buildDockerTaskLogsOptions(options TaskLogsOptions) container.LogsOptions {
	limit := options.Limit
	if limit <= 0 {
		limit = defaultServiceLogsLimit
	}

	logsOptions := container.LogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Timestamps: true,
		Follow:     options.Follow,
		Tail:       strconv.Itoa(limit),
	}

	if options.Since != nil {
		logsOptions.Since = options.Since.UTC().Format(time.RFC3339Nano)
	}
	if options.Until != nil {
		logsOptions.Until = options.Until.UTC().Format(time.RFC3339Nano)
	}

	return logsOptions
}

// Docker applies Tail to each task; merge by timestamp before enforcing the service-wide limit.
func latestServiceLogLines(lines []string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = defaultServiceLogsLimit
	}
	type timestampedLine struct {
		at   time.Time
		text string
	}
	ordered := make([]timestampedLine, 0, len(lines))
	for _, line := range lines {
		token, _, _ := strings.Cut(line, " ")
		at, err := time.Parse(time.RFC3339Nano, token)
		if err != nil {
			return nil, errors.New("service log line has no valid Docker timestamp")
		}
		ordered = append(ordered, timestampedLine{at: at, text: line})
	}
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].at.Before(ordered[j].at) })
	if len(ordered) > limit {
		ordered = ordered[len(ordered)-limit:]
	}
	result := make([]string, 0, len(ordered))
	for _, line := range ordered {
		result = append(result, line.text)
	}
	return result, nil
}

func readServiceLogLines(reader io.Reader, byteLimit, lineByteLimit int) (ServiceLogsResult, error) {
	collector := newBoundedLogLineCollector(byteLimit, lineByteLimit)
	if err := copyDockerLogStream(reader, collector, collector); err != nil {
		return ServiceLogsResult{}, err
	}
	collector.Flush()

	return ServiceLogsResult{
		Lines:            collector.Lines(),
		Truncated:        collector.Truncated(),
		AppliedByteLimit: byteLimit,
	}, nil
}

type boundedLogLineCollector struct {
	byteLimit     int
	lineByteLimit int
	lines         []string
	line          []byte
	retainedBytes int
	truncated     bool
}

func newBoundedLogLineCollector(byteLimit, lineByteLimit int) *boundedLogLineCollector {
	if lineByteLimit > byteLimit {
		lineByteLimit = byteLimit
	}

	return &boundedLogLineCollector{
		byteLimit:     byteLimit,
		lineByteLimit: lineByteLimit,
	}
}

func (c *boundedLogLineCollector) Write(payload []byte) (int, error) {
	written := len(payload)
	for len(payload) > 0 {
		newlineIndex := bytes.IndexByte(payload, '\n')
		if newlineIndex < 0 {
			c.appendLinePart(payload)
			break
		}

		c.appendLinePart(payload[:newlineIndex])
		c.finishLine()
		payload = payload[newlineIndex+1:]
	}

	return written, nil
}

func (c *boundedLogLineCollector) Flush() {
	if len(c.line) > 0 {
		c.finishLine()
	}
}

func (c *boundedLogLineCollector) Lines() []string {
	return c.lines
}

func (c *boundedLogLineCollector) Truncated() bool {
	return c.truncated
}

func (c *boundedLogLineCollector) appendLinePart(part []byte) {
	remaining := c.lineByteLimit - len(c.line)
	if remaining <= 0 {
		if len(part) > 0 {
			c.truncated = true
		}
		return
	}
	if len(part) > remaining {
		c.line = append(c.line, part[:remaining]...)
		c.truncated = true
		return
	}

	c.line = append(c.line, part...)
}

func (c *boundedLogLineCollector) finishLine() {
	line := string(bytes.TrimSpace(c.line))
	c.line = c.line[:0]
	if line == "" {
		return
	}

	lineBytes := len(line) + 1
	c.lines = append(c.lines, line)
	c.retainedBytes += lineBytes
	for c.retainedBytes > c.byteLimit && len(c.lines) > 0 {
		c.retainedBytes -= len(c.lines[0]) + 1
		c.lines[0] = ""
		c.lines = c.lines[1:]
		c.truncated = true
	}
}

func copyDockerLogStream(reader io.Reader, stdout, stderr io.Writer) error {
	bufReader := bufio.NewReader(reader)
	header := make([]byte, dockerLogFrameHeaderSize)

	for {
		n, err := io.ReadFull(bufReader, header)
		if err != nil {
			return handleDockerLogHeaderReadError(stdout, header[:n], err)
		}

		if !isDockerLogFrameHeader(header) {
			return copyPlainDockerLogStream(stdout, header, bufReader)
		}

		if err = copyDockerLogFrame(bufReader, header, stdout, stderr); err != nil {
			return err
		}
	}
}

func handleDockerLogHeaderReadError(writer io.Writer, headerPart []byte, err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}

	_, err = writer.Write(headerPart)
	return err
}

func copyPlainDockerLogStream(writer io.Writer, header []byte, reader io.Reader) error {
	if _, err := writer.Write(header); err != nil {
		return err
	}

	_, err := io.Copy(writer, reader)
	return err
}

func copyDockerLogFrame(reader io.Reader, header []byte, stdout, stderr io.Writer) error {
	frameSize := int64(binary.BigEndian.Uint32(header[4:dockerLogFrameHeaderSize]))
	if header[0] == dockerSystemerrStreamID {
		return readDockerLogSystemError(reader, frameSize)
	}

	frameWriter := stdout
	if dockerLogStreamName(header[0]) == stderrLogStream {
		frameWriter = stderr
	}
	_, err := io.CopyN(frameWriter, reader, frameSize)
	return err
}

func readDockerLogSystemError(reader io.Reader, frameSize int64) error {
	message := make([]byte, min(frameSize, dockerLogErrorMaxBytes))
	if _, err := io.ReadFull(reader, message); err != nil {
		return err
	}
	if frameSize > int64(len(message)) {
		return fmt.Errorf("error from daemon in stream (truncated): %s", message)
	}
	return fmt.Errorf("error from daemon in stream: %s", message)
}

type dockerLogEntryWriter struct {
	ctx           context.Context
	stream        string
	entries       chan<- LogEntry
	line          []byte
	lineByteLimit int
}

func newDockerLogEntryWriter(
	ctx context.Context,
	stream string,
	entries chan<- LogEntry,
	lineByteLimit int,
) *dockerLogEntryWriter {
	return &dockerLogEntryWriter{
		ctx:           ctx,
		stream:        stream,
		entries:       entries,
		lineByteLimit: lineByteLimit,
	}
}

func (w *dockerLogEntryWriter) Write(payload []byte) (int, error) {
	written := 0
	for len(payload) > 0 {
		newlineIndex := bytes.IndexByte(payload, '\n')
		partLength := len(payload)
		if newlineIndex >= 0 {
			partLength = newlineIndex
		}
		if len(w.line)+partLength > w.lineByteLimit {
			return written, fmt.Errorf("docker log line exceeds %d bytes", w.lineByteLimit)
		}

		w.line = append(w.line, payload[:partLength]...)
		written += partLength
		payload = payload[partLength:]
		if newlineIndex < 0 {
			continue
		}

		written++
		payload = payload[1:]
		if err := w.flushLine(); err != nil {
			return written, err
		}
	}

	return written, nil
}

func (w *dockerLogEntryWriter) Flush() error {
	if len(w.line) == 0 {
		return nil
	}

	return w.flushLine()
}

func (w *dockerLogEntryWriter) flushLine() error {
	line := string(w.line)
	w.line = w.line[:0]

	return sendDockerLogLine(w.ctx, w.stream, line, w.entries)
}

func readDockerLogEntries(ctx context.Context, reader io.Reader, entries chan<- LogEntry) error {
	stdout := newDockerLogEntryWriter(ctx, defaultLogStream, entries, serviceLogsMaxLineBytes)
	stderr := newDockerLogEntryWriter(ctx, stderrLogStream, entries, serviceLogsMaxLineBytes)
	if err := copyDockerLogStream(reader, stdout, stderr); err != nil {
		return err
	}
	if err := stdout.Flush(); err != nil {
		return err
	}

	return stderr.Flush()
}

const (
	defaultLogStream = "stdout"
	stderrLogStream  = "stderr"

	dockerStdoutStreamID    byte = 1
	dockerStderrStreamID    byte = 2
	dockerSystemerrStreamID byte = 3
)

func isDockerLogFrameHeader(header []byte) bool {
	if len(header) != dockerLogFrameHeaderSize {
		return false
	}

	if header[1] != 0 || header[2] != 0 || header[3] != 0 {
		return false
	}

	return header[0] == dockerStdoutStreamID || header[0] == dockerStderrStreamID || header[0] == dockerSystemerrStreamID
}

func dockerLogStreamName(stream byte) string {
	if stream == dockerStderrStreamID {
		return stderrLogStream
	}

	return defaultLogStream
}

func sendDockerLogLine(ctx context.Context, stream string, rawLine string, entries chan<- LogEntry) error {
	entry, ok := parseDockerLogEntry(stream, rawLine)
	if !ok {
		return nil
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case entries <- entry:
		return nil
	}
}

func parseDockerLogEntry(stream string, rawLine string) (LogEntry, bool) {
	line := strings.TrimRight(rawLine, "\r\n")
	if strings.TrimSpace(line) == "" {
		return LogEntry{}, false
	}

	timestampRaw, message, ok := strings.Cut(line, " ")
	if !ok {
		return LogEntry{
			Stream:  stream,
			Message: strings.TrimSpace(line),
		}, true
	}

	timestamp, err := time.Parse(time.RFC3339Nano, timestampRaw)
	if err != nil {
		return LogEntry{
			Stream:  stream,
			Message: strings.TrimSpace(line),
		}, true
	}

	return LogEntry{
		Timestamp: timestamp.UTC(),
		Stream:    stream,
		Message:   strings.TrimRight(message, "\r"),
	}, true
}

// ProjectServiceSpec maps a Docker service spec into the compact service projection.
func ProjectServiceSpec(spec dockerswarm.ServiceSpec) ServiceSpec {
	mode, replicas := resolveServiceDeployMode(spec.Mode)

	mapped := ServiceSpec{
		Mode:     mode,
		Replicas: replicas,
		Labels:   cloneStringMap(spec.Labels),
		Network:  toServiceNetworks(spec.TaskTemplate.Networks),
	}

	containerSpec := spec.TaskTemplate.ContainerSpec
	if containerSpec != nil {
		mapped.Image = containerSpec.Image
		mapped.Secrets = toServiceSecrets(containerSpec)
		mapped.Configs = toServiceConfigRefs(containerSpec.Configs)
		for _, m := range containerSpec.Mounts {
			if m.Type == mount.TypeVolume && m.Source != "" {
				mapped.NamedVolumes = append(mapped.NamedVolumes, m.Source)
			}
		}
	}

	if resources := spec.TaskTemplate.Resources; resources != nil && resources.Reservations != nil {
		mapped.RequestedRAMBytes = resources.Reservations.MemoryBytes
		mapped.RequestedCPUNano = resources.Reservations.NanoCPUs
	}
	if resources := spec.TaskTemplate.Resources; resources != nil && resources.Limits != nil {
		mapped.LimitRAMBytes = resources.Limits.MemoryBytes
		mapped.LimitCPUNano = resources.Limits.NanoCPUs
	}

	return mapped
}

func resolveServiceDeployMode(mode dockerswarm.ServiceMode) (string, uint64) {
	switch {
	case mode.Replicated != nil:
		replicas := uint64(0)
		if mode.Replicated.Replicas != nil {
			replicas = *mode.Replicated.Replicas
		}
		return consts.ServiceModeReplicated, replicas
	case mode.Global != nil:
		return consts.ServiceModeGlobal, 0
	case mode.ReplicatedJob != nil:
		replicas := uint64(0)
		if mode.ReplicatedJob.MaxConcurrent != nil {
			replicas = *mode.ReplicatedJob.MaxConcurrent
		}
		return consts.ServiceModeReplicatedJob, replicas
	case mode.GlobalJob != nil:
		return consts.ServiceModeGlobalJob, 0
	default:
		return "unknown", 0
	}
}

func toPreviousServiceSpec(previous *dockerswarm.ServiceSpec) *ServiceSpec {
	if previous == nil {
		return nil
	}

	mapped := ProjectServiceSpec(*previous)

	return &mapped
}

func toServiceUpdateStatus(status *dockerswarm.UpdateStatus) *ServiceUpdateStatus {
	if status == nil {
		return nil
	}

	startedAt := time.Time{}
	if status.StartedAt != nil {
		startedAt = *status.StartedAt
	}

	completedAt := time.Time{}
	if status.CompletedAt != nil {
		completedAt = *status.CompletedAt
	}

	return &ServiceUpdateStatus{
		State:       status.State,
		StartedAt:   startedAt,
		CompletedAt: completedAt,
		Message:     status.Message,
	}
}

func toServiceSecrets(containerSpec *dockerswarm.ContainerSpec) []ServiceSecret {
	if containerSpec == nil || len(containerSpec.Secrets) == 0 {
		return nil
	}

	mapped := make([]ServiceSecret, 0, len(containerSpec.Secrets))
	for _, secret := range containerSpec.Secrets {
		if secret == nil {
			continue
		}

		target := ""
		if secret.File != nil {
			target = secret.File.Name
		}

		secretName := secret.SecretName
		if secretName == "" {
			secretName = secret.SecretID
		}

		mapped = append(mapped, ServiceSecret{
			SecretID:   secret.SecretID,
			SecretName: secretName,
			Target:     target,
		})
	}
	if len(mapped) == 0 {
		return nil
	}

	return mapped
}

func toServiceConfigRefs(rawRefs []*dockerswarm.ConfigReference) []ServiceConfig {
	if len(rawRefs) == 0 {
		return nil
	}

	mapped := make([]ServiceConfig, 0, len(rawRefs))
	for _, rawRef := range rawRefs {
		if rawRef == nil {
			continue
		}

		target := ""
		if rawRef.File != nil {
			target = rawRef.File.Name
		}

		configName := rawRef.ConfigName
		if configName == "" {
			configName = rawRef.ConfigID
		}

		mapped = append(mapped, ServiceConfig{
			ConfigID:   rawRef.ConfigID,
			ConfigName: configName,
			Target:     target,
		})
	}

	return mapped
}

func toServiceNetworks(networks []dockerswarm.NetworkAttachmentConfig) []ServiceNetwork {
	if len(networks) == 0 {
		return nil
	}

	mapped := make([]ServiceNetwork, 0, len(networks))
	for _, network := range networks {
		mapped = append(mapped, ServiceNetwork{
			Target:  network.Target,
			Aliases: network.Aliases,
		})
	}

	return mapped
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}

	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func (m *serviceManager) inspect(
	ctx context.Context,
	serviceRef ServiceReference,
) (dockerswarm.Service, string, error) {
	return m.inspectService(ctx, serviceRef.Name())
}

func (m *serviceManager) inspectService(
	ctx context.Context,
	fullServiceName string,
) (dockerswarm.Service, string, error) {
	service, _, err := m.dockerClient.ServiceInspectWithRaw(ctx, fullServiceName, dockerswarm.ServiceInspectOptions{})
	if err != nil {
		if isNotFoundErr(err) {
			return dockerswarm.Service{}, fullServiceName, fmt.Errorf("%w: %w", ErrServiceNotFound, err)
		}

		return dockerswarm.Service{}, fullServiceName, fmt.Errorf("inspect service %s: %w",
			fullServiceName, classifyDockerError(err))
	}

	return service, fullServiceName, nil
}

func stackServiceNameFromFullName(stackName string, fullName string) string {
	prefix := stackName + "_"
	if strings.HasPrefix(fullName, prefix) {
		return strings.TrimPrefix(fullName, prefix)
	}

	return fullName
}
