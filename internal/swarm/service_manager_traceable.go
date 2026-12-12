package swarm

import (
	"context"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

func (t traceableServiceManager) Inspect(ctx context.Context, serviceIDOrName string) (dockerswarm.Service, error) {
	ctx, span := t.tracer.Start(ctx, "swarm.InspectService", trace.WithAttributes(
		tracing.ResourceServiceID.String(serviceIDOrName),
	))
	defer span.End()
	service, err := t.serviceManager.Inspect(ctx, serviceIDOrName)
	if err != nil {
		tracing.FailSpan(span, err)
		return dockerswarm.Service{}, err
	}
	span.SetAttributes(tracing.ResourceServiceID.String(service.ID))
	span.SetStatus(codes.Ok, "")
	return service, nil
}

func (t traceableServiceManager) LogTail(ctx context.Context, serviceID string, byteLimit int) ([]byte, bool, error) {
	ctx, span := t.tracer.Start(ctx, "swarm.ServiceLogTail", trace.WithAttributes(
		tracing.ResourceServiceID.String(serviceID),
	))
	defer span.End()
	logs, truncated, err := t.serviceManager.LogTail(ctx, serviceID, byteLimit)
	if err != nil {
		tracing.FailSpan(span, err)
	} else {
		span.SetStatus(codes.Ok, "")
	}
	return logs, truncated, err
}

func (t traceableServiceManager) Create(
	ctx context.Context,
	spec dockerswarm.ServiceSpec,
	options dockerswarm.ServiceCreateOptions,
) (string, error) {
	ctx, span := t.tracer.Start(ctx, "swarm.CreateService", trace.WithAttributes(
		tracing.ResourceServiceName.String(spec.Name),
	))
	defer span.End()
	id, err := t.serviceManager.Create(ctx, spec, options)
	if err != nil {
		tracing.FailSpan(span, err)
		return "", err
	}
	span.SetAttributes(tracing.ResourceServiceID.String(id))
	span.SetStatus(codes.Ok, "")
	return id, nil
}

func (t traceableServiceManager) Update(
	ctx context.Context,
	serviceID string,
	version dockerswarm.Version,
	spec dockerswarm.ServiceSpec,
	options dockerswarm.ServiceUpdateOptions,
) error {
	ctx, span := t.tracer.Start(ctx, "swarm.UpdateService", trace.WithAttributes(
		tracing.ResourceServiceID.String(serviceID),
		tracing.ResourceServiceName.String(spec.Name),
	))
	defer span.End()
	err := t.serviceManager.Update(ctx, serviceID, version, spec, options)
	if err != nil {
		tracing.FailSpan(span, err)
		return err
	}
	span.SetStatus(codes.Ok, "")
	return nil
}

type traceableServiceManager struct {
	tracer         trace.Tracer
	serviceManager ServiceManager
}

func traceServiceManager(tracer trace.Tracer, serviceManager ServiceManager) ServiceManager {
	return &traceableServiceManager{
		tracer:         tracer,
		serviceManager: serviceManager,
	}
}

func (t traceableServiceManager) GetReplicas(ctx context.Context, serviceRef ServiceReference) (uint64, error) {
	ctx, span := t.startServiceSpan(ctx, "swarm.GetServiceReplicas", serviceRef)
	defer span.End()

	replicas, err := t.serviceManager.GetReplicas(ctx, serviceRef)
	if err != nil {
		tracing.FailSpan(span, err)
		return 0, err
	}

	span.SetAttributes(tracing.ResourceServiceReplicas.Int64(int64(replicas))) //nolint:gosec // nn
	span.SetStatus(codes.Ok, "")

	return replicas, nil
}

func (t traceableServiceManager) ListServices(
	ctx context.Context,
	filter ListServicesFilter,
) ([]StackService, error) {
	attributes := make([]attribute.KeyValue, 0, 1)
	if filter.Stack != "" {
		attributes = append(attributes, tracing.ResourceStackName.String(filter.Stack))
	}

	ctx, span := t.tracer.Start(ctx, "swarm.ListServices", trace.WithAttributes(attributes...))
	defer span.End()

	services, err := t.serviceManager.ListServices(ctx, filter)
	if err != nil {
		tracing.FailSpan(span, err)
		return nil, err
	}

	span.SetAttributes(tracing.ServicesCount.Int(len(services)))
	span.SetStatus(codes.Ok, "")

	return services, nil
}

func (t traceableServiceManager) Remove(ctx context.Context, serviceIDOrName string) error {
	ctx, span := t.tracer.Start(ctx, "swarm.RemoveService", trace.WithAttributes(
		tracing.ResourceServiceID.String(serviceIDOrName),
	))
	defer span.End()

	err := t.serviceManager.Remove(ctx, serviceIDOrName)
	if err != nil {
		tracing.FailSpan(span, err)
		return err
	}

	span.SetStatus(codes.Ok, "")

	return nil
}

func (t traceableServiceManager) Scale(ctx context.Context, serviceRef ServiceReference, replicas uint64) error {
	ctx, span := t.startServiceSpan(ctx, "swarm.ScaleService", serviceRef)
	defer span.End()

	span.SetAttributes(tracing.ResourceServiceReplicas.Int64(int64(replicas))) //nolint:gosec // nn

	err := t.serviceManager.Scale(ctx, serviceRef, replicas)
	if err != nil {
		tracing.FailSpan(span, err)
		return err
	}

	span.SetStatus(codes.Ok, "")

	return nil
}

func (t traceableServiceManager) ScaleByID(
	ctx context.Context,
	serviceID string,
	replicas uint64,
) (ServiceScaleResult, error) {
	ctx, span := t.tracer.Start(ctx, "swarm.ScaleServiceByID", trace.WithAttributes(
		tracing.ResourceServiceID.String(serviceID),
		tracing.ResourceServiceReplicas.Int64(int64(replicas)), //nolint:gosec // Replicas originate from an int64 API field.
	))
	defer span.End()

	result, err := t.serviceManager.ScaleByID(ctx, serviceID, replicas)
	if err != nil {
		tracing.FailSpan(span, err)
		return ServiceScaleResult{}, err
	}
	span.SetStatus(codes.Ok, "")
	return result, nil
}

func (t traceableServiceManager) Restart(ctx context.Context, serviceRef ServiceReference) (uint64, error) {
	ctx, span := t.startServiceSpan(ctx, "swarm.RestartService", serviceRef)
	defer span.End()

	replicas, err := t.serviceManager.Restart(ctx, serviceRef)
	if err != nil {
		tracing.FailSpan(span, err)
		return 0, err
	}

	span.SetAttributes(tracing.ResourceServiceReplicas.Int64(int64(replicas))) //nolint:gosec // nn
	span.SetStatus(codes.Ok, "")

	return replicas, nil
}

func (t traceableServiceManager) RerunJob(ctx context.Context, serviceRef ServiceReference) error {
	ctx, span := t.startServiceSpan(ctx, "swarm.RerunJob", serviceRef)
	defer span.End()

	if err := t.serviceManager.RerunJob(ctx, serviceRef); err != nil {
		tracing.FailSpan(span, err)
		return err
	}

	span.SetStatus(codes.Ok, "")
	return nil
}

func (t traceableServiceManager) GetStatus(ctx context.Context, serviceRef ServiceReference) (ServiceStatus, error) {
	ctx, span := t.startServiceSpan(ctx, "swarm.GetServiceStatus", serviceRef)
	defer span.End()

	status, err := t.serviceManager.GetStatus(ctx, serviceRef)
	if err != nil {
		tracing.FailSpan(span, err)
		return ServiceStatus{}, err
	}

	span.SetStatus(codes.Ok, "")

	return status, nil
}

func (t traceableServiceManager) ListTasks(ctx context.Context, serviceIDOrName string) ([]ServiceTask, error) {
	ctx, span := t.tracer.Start(ctx, "swarm.ListTasks", trace.WithAttributes(
		tracing.ResourceServiceID.String(serviceIDOrName),
	))
	defer span.End()

	tasks, err := t.serviceManager.ListTasks(ctx, serviceIDOrName)
	if err != nil {
		tracing.FailSpan(span, err)
		return nil, err
	}

	span.SetAttributes(tracing.TasksCount.Int(len(tasks)))
	span.SetStatus(codes.Ok, "")

	return tasks, nil
}

func (t traceableServiceManager) GetTask(ctx context.Context, taskID string) (ServiceTaskDetails, error) {
	ctx, span := t.tracer.Start(ctx, "swarm.GetTask", trace.WithAttributes(
		tracing.TaskID.String(taskID),
	))
	defer span.End()

	task, err := t.serviceManager.GetTask(ctx, taskID)
	if err != nil {
		tracing.FailSpan(span, err)
		return ServiceTaskDetails{}, err
	}

	span.SetAttributes(tracing.ResourceServiceID.String(task.ServiceID))
	span.SetStatus(codes.Ok, "")

	return task, nil
}

func (t traceableServiceManager) Get(ctx context.Context, serviceRef ServiceReference) (Service, error) {
	ctx, span := t.startServiceSpan(ctx, "swarm.GetService", serviceRef)
	defer span.End()

	service, err := t.serviceManager.Get(ctx, serviceRef)
	if err != nil {
		tracing.FailSpan(span, err)
		return Service{}, err
	}

	span.SetAttributes(tracing.ResourceServiceID.String(service.ID))
	span.SetStatus(codes.Ok, "")

	return service, nil
}

func (t traceableServiceManager) Logs(
	ctx context.Context,
	serviceRef ServiceReference,
	options ServiceLogsOptions,
) (ServiceLogsResult, error) {
	ctx, span := t.startServiceSpan(ctx, "swarm.Logs", serviceRef)
	defer span.End()

	span.SetAttributes(tracing.LogsLimit.Int(options.Limit))
	t.setTimeAttribute(span, tracing.LogsSince, options.Since)
	t.setTimeAttribute(span, tracing.LogsUntil, options.Until)

	logs, err := t.serviceManager.Logs(ctx, serviceRef, options)
	if err != nil {
		tracing.FailSpan(span, err)
		return ServiceLogsResult{}, err
	}

	span.SetAttributes(tracing.LogsCount.Int(len(logs.Lines)))
	span.SetStatus(codes.Ok, "")

	return logs, nil
}

func (t traceableServiceManager) TaskLogs(
	ctx context.Context,
	taskID string,
	options TaskLogsOptions,
) (<-chan LogEntry, <-chan error, error) {
	ctx, span := t.tracer.Start(ctx, "swarm.TaskLogs", trace.WithAttributes(
		tracing.TaskID.String(taskID),
		tracing.LogsFollow.Bool(options.Follow),
		tracing.LogsLimit.Int(options.Limit),
	))
	t.setTimeAttribute(span, tracing.LogsSince, options.Since)
	t.setTimeAttribute(span, tracing.LogsUntil, options.Until)

	entries, errs, err := t.serviceManager.TaskLogs(ctx, taskID, options)
	if err != nil {
		tracing.FailSpan(span, err)
		span.End()
		return nil, nil, err
	}

	return entries, errs, nil
}

func (t traceableServiceManager) startServiceSpan(
	ctx context.Context,
	name string,
	serviceRef ServiceReference,
) (context.Context, trace.Span) {
	return t.tracer.Start(ctx, name, trace.WithAttributes(
		tracing.ResourceStackName.String(serviceRef.StackName()),
		tracing.ResourceServiceName.String(serviceRef.ServiceName()),
	))
}

func (t traceableServiceManager) setTimeAttribute(span trace.Span, key attribute.Key, value *time.Time) {
	if value == nil {
		return
	}

	span.SetAttributes(key.String(value.Format(time.RFC3339Nano)))
}
