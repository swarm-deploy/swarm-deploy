package tools

import (
	"context"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/githosting"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/artifact"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/logparser"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
	"go.opentelemetry.io/otel/trace"
)

const selfMetricsNamePrefix = "swarm_deploy_"

// Executor provides built-in assistant tools.
type Executor struct {
	tools               map[string]routing.Tool
	definitions         []routing.ToolDefinition
	requests            map[string]any
	metrics             metrics.MCP
	tracer              trace.Tracer
	configToolAllowlist map[string]struct{}
}

// NewExecutor creates an assistant tool executor from service components.
func NewExecutor(
	resourcesModule *resources.Module,
	nodes NodesReader,
	gitopsModule *gitops.Module,
	selfHeal *usecase.ServiceSelfHealChanger,
	imagePinner *usecase.ServiceImagePinner,
	deployments *deploymentstore.Store,
	alertModule *alertmanagement.Module,
	eventModule *event.Module,
	swarmService *swarm.Swarm,
	taskLogs *logparser.Service,
	recommendations RecommendationsReader,
	imageVersionResolver ImageVersionResolver,
	hostingProviders *githosting.ProviderManager,
	stacks []config.StackSpec,
	mcpMetrics metrics.MCP,
	spec config.Spec,
	journal DockerEventReader, // optional: nil when Node Journal is disabled
	profiles ResourceProfileQuery, // optional: nil when resource profiles are disabled
	cronReader CronReader, // optional: nil when Cron is disabled
	releaseReaders ...ReleaseReader,
) *Executor {
	toolComponents := []routing.Tool{
		NewListHistoryEvents(eventModule.History),
		NewAlertList(alertModule.Store),
		NewAlertGet(alertModule.Store),
		NewDeploymentList(deployments),
		NewDeploymentGet(deployments),
		NewSyncPauseGet(gitopsModule.SyncPauses),
		NewSyncPauseSet(gitopsModule.SyncPauses),
		NewSyncPauseResume(gitopsModule.SyncPauses),
		NewSync(gitopsModule.Controller),
		NewListNodes(nodes),
		NewDockerNetworkList(resourcesModule.NetworkStore),
		NewDockerPluginList(swarmService.Plugins),
		NewDockerSecretList(swarmService.Secrets),
		NewServiceList(resourcesModule.ServiceStore),
		NewGetServiceLogs(swarmService.Services),
		NewListServiceTasks(swarmService.Services),
		NewGetTaskLogs(taskLogs),
		NewGetServiceSpec(swarmService.Services),
		NewServiceHealthGet(
			swarmService.Services, nodes, alertModule.Store, deployments,
		),
		NewDNSNameResolve(),
		NewTLSCertificateCheck(),
		NewPingWebRoutes(resourcesModule.ServiceStore),
		NewGetDependencyGraph(resourcesModule.ServiceStore),
		NewRecommendationList(recommendations),
		NewSetServiceReplicas(swarmService.Services, eventModule.Dispatcher),
		NewRestartService(swarmService.Services, eventModule.Dispatcher),
		NewGetActualImageVersion(imageVersionResolver),
		NewGitRepositoryDiagnostics(gitopsModule.GitRepository, gitopsModule.Store, alertModule.Store,
			spec.GitOps.Git.Repository),
		NewListGitCommits(gitopsModule.GitRepository),
		NewGitCommitDiff(gitopsModule.GitRepository, stacks, gitopsModule.Differ),
		NewGetExternalRepositoryLatestRelease(hostingProviders),
		NewDate(spec.System.Timezone.Location()),
		NewSelfMetricsList(prometheus.DefaultGatherer, selfMetricsNamePrefix),
		NewOutboxStatusGet(eventModule.Outbox),
		NewReportPromptInjection(eventModule.Dispatcher),
	}
	toolComponents = appendOptionalReadTools(
		toolComponents, journal, resourcesModule.ServiceStore, releaseReaders, profiles,
	)
	toolComponents = appendOptionalWriteTools(toolComponents, selfHeal, imagePinner)

	allowed := config.NormalizeAssistantToolAllowlist(spec.Assistant.Tools)
	if cronReader != nil {
		for _, tool := range newCronTools(cronReader, spec.Web.BasePath) {
			name := string(tool.Definition().Name)
			if _, ok := allowed[name]; len(allowed) == 0 || ok {
				toolComponents = append(toolComponents, tool)
			}
		}
	}
	toolComponents = append(toolComponents, newSwarmDeployConfigGet(spec, allowed, toolComponents))

	tools := make(map[string]routing.Tool, len(toolComponents))
	requests := make(map[string]any, len(toolComponents))
	definitions := make([]routing.ToolDefinition, 0, len(toolComponents))

	for _, tool := range toolComponents {
		definition := tool.Definition()
		toolName := string(definition.Name)
		tools[toolName] = tool
		requests[toolName] = definition.Request
		definitions = append(definitions, definition)
	}

	return &Executor{
		tools:               tools,
		definitions:         definitions,
		requests:            requests,
		metrics:             mcpMetrics,
		tracer:              otel.Tracer("github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"),
		configToolAllowlist: allowed,
	}
}

func appendOptionalWriteTools(
	components []routing.Tool,
	selfHeal *usecase.ServiceSelfHealChanger,
	imagePinner *usecase.ServiceImagePinner,
) []routing.Tool {
	if selfHeal != nil {
		components = append(components,
			&serviceSelfHeal{
				name:           config.AssistantToolNameServiceSelfHealEnable,
				desiredEnabled: true,
				publish:        selfHeal.Publish,
			},
			&serviceSelfHeal{
				name:           config.AssistantToolNameServiceSelfHealDisable,
				desiredEnabled: false,
				publish:        selfHeal.Publish,
			},
		)
	}
	if imagePinner != nil {
		components = append(components, &serviceImagePin{publish: imagePinner.Publish})
	}
	return components
}

func appendOptionalReadTools(
	components []routing.Tool,
	journal DockerEventReader,
	services ServicesReader,
	readers []ReleaseReader,
	profiles ResourceProfileQuery,
) []routing.Tool {
	components = append(components, resourceProfileTools(profiles)...)
	if journal != nil {
		components = append(components, NewDockerEventList(journal, time.Now, services), NewDockerEventGet(journal))
	}
	if len(readers) == 0 {
		return components
	}
	return append(components, NewReleaseList(readers[0]), NewReleaseGet(readers[0]))
}

// RegisterDeploymentTimelineTool adds the shared projection before assistant execution starts.
func (e *Executor) RegisterDeploymentTimelineTool(builder DeploymentTimelineBuilder) {
	e.registerTools(NewDeploymentTimelineGet(builder))
}

// RegisterIncidentContextTool adds the correlated incident dossier tool before assistant execution starts.
func (e *Executor) RegisterIncidentContextTool(builder IncidentDossierBuilder) {
	e.registerTools(NewIncidentContextGet(builder, e.nodeJournalAllowed()))
}

func (e *Executor) nodeJournalAllowed() bool {
	if len(e.configToolAllowlist) == 0 {
		return true
	}
	_, allowed := e.configToolAllowlist[string(config.AssistantToolNameDockerEventList)]
	return allowed
}

// RegisterTargetResolveTool adds the unified target resolution tool before assistant execution starts.
func (e *Executor) RegisterTargetResolveTool(
	services ServicesReader,
	gitopsState modelstore.ReadStore,
	stacks func() []config.StackSpec,
	alerts AlertReader,
	semantic SemanticServiceFinder,
) {
	e.registerTools(NewTargetResolve(services, gitopsState, stacks, alerts, semantic))
}

// RegisterArtifactTools adds durable artifact catalog tools before assistant execution starts.
func (e *Executor) RegisterArtifactTools(repository artifact.Repository) {
	e.registerTools(NewArtifactSearch(repository))
}

// RegisterPostmortemTools adds the postmortem application service tools before assistant execution starts.
func (e *Executor) RegisterPostmortemTools(service PostmortemService) {
	e.registerTools(
		NewPostmortemSearch(service), NewPostmortemGet(service), NewPostmortemGenerate(service),
	)
}

func (e *Executor) registerTools(components ...routing.Tool) {
	for _, tool := range components {
		definition := tool.Definition()
		toolName := string(definition.Name)
		e.tools[toolName] = tool
		e.requests[toolName] = definition.Request
		e.definitions = append(e.definitions, definition)
	}
}

// Definitions returns available assistant tool metadata.
func (e *Executor) Definitions() []routing.ToolDefinition {
	return e.definitions
}

// Execute runs a tool by name.
func (e *Executor) Execute(ctx context.Context, req routing.Request) (string, error) {
	encoded, _, err := e.ExecuteWithUsage(ctx, req)
	return encoded, err
}

// ExecuteWithUsage runs a tool by name and returns any auxiliary token usage reported by the tool.
func (e *Executor) ExecuteWithUsage(
	ctx context.Context, req routing.Request,
) (string, conversation.TokenUsage, error) {
	if req.ToolName == configGetToolName {
		encoded, err := e.executeConfigGet(ctx, req)
		return encoded, conversation.TokenUsage{}, err
	}

	raw, _ := req.Payload.(string)
	ctx, span := e.tracer.Start(ctx, "tool "+req.ToolName, trace.WithAttributes(
		semconv.GenAIOperationNameExecuteTool,
		tracing.GenAIToolName.String(req.ToolName),
		tracing.GenAIToolType.String("function"),
		tracing.GenAIToolCallArguments.String(raw),
	))
	defer span.End()
	if req.ToolCallID != "" {
		span.SetAttributes(tracing.GenAIToolCallID.String(req.ToolCallID))
	}

	startedAt := time.Now()
	success := false
	defer func() {
		e.metrics.RecordToolExecution(req.ToolName, success, time.Since(startedAt))
	}()

	tool, ok := e.tools[req.ToolName]
	if !ok {
		tracing.FailSpan(span, errors.New("tool not found"))
		e.metrics.RecordUnknownTool(req.ToolName)

		return "", conversation.TokenUsage{}, fmt.Errorf("unknown tool %q", req.ToolName)
	}

	span.SetAttributes(tracing.GenAIToolDescription.String(tool.Definition().Description))

	decodedPayload, err := decodeToolRequestPayload(req.Payload, e.requests[req.ToolName])
	if err != nil {
		tracing.FailSpan(span, fmt.Errorf("failed to decode payload: %w", err))

		return "", conversation.TokenUsage{}, fmt.Errorf("decode %q request payload: %w", req.ToolName, err)
	}
	req.Payload = decodedPayload

	slog.InfoContext(ctx, "[assistant-tool] executing tool",
		slog.String("tool.name", req.ToolName),
		slog.Any("request", req.Payload),
	)

	result, err := tool.Execute(ctx, req)
	if err != nil {
		tracing.FailSpan(span, fmt.Errorf("failed to execute tool: %w", err))

		return "", result.Usage, err
	}

	encoded, err := json.Marshal(result.Payload, jsonv1.DefaultOptionsV1())
	if err != nil {
		tracing.FailSpan(span, fmt.Errorf("failed to encode payload: %w", err))

		return "", result.Usage, fmt.Errorf("encode %q tool response: %w", req.ToolName, err)
	}

	if toolResultCanBeTraced(req.ToolName) {
		span.SetAttributes(tracing.GenAIToolCallResult.String(string(encoded)))
	} else {
		span.SetAttributes(tracing.AssistantToolResultChars.Int(utf8.RuneCount(encoded)))
	}
	span.SetStatus(codes.Ok, "success")

	success = true
	return string(encoded), result.Usage, nil
}

// The global configuration tool validates its own raw arguments and records only execution metadata.
func (e *Executor) executeConfigGet(ctx context.Context, req routing.Request) (encoded string, resultErr error) {
	ctx, span := e.tracer.Start(ctx, "tool "+configGetToolName, trace.WithAttributes(
		semconv.GenAIOperationNameExecuteTool,
		tracing.GenAIToolName.String(configGetToolName),
	))
	if req.ToolCallID != "" {
		span.SetAttributes(tracing.GenAIToolCallID.String(req.ToolCallID))
	}
	startedAt := time.Now()
	defer func() {
		duration := time.Since(startedAt)
		success := resultErr == nil
		e.metrics.RecordToolExecution(configGetToolName, success, duration)
		if success {
			span.SetStatus(codes.Ok, "")
		} else {
			span.SetStatus(codes.Error, "")
		}
		span.SetAttributes(tracing.AssistantToolResultChars.Int(utf8.RuneCountInString(encoded)))
		span.End()

		slog.InfoContext(ctx, "[assistant-tool] configuration lookup finished",
			slog.String("tool.name", configGetToolName),
			slog.Bool("success", success),
			slog.Duration("duration", duration),
			slog.Int("response_size", len(encoded)),
		)
	}()

	if len(e.configToolAllowlist) > 0 {
		if _, allowed := e.configToolAllowlist[configGetToolName]; !allowed {
			return "", errors.New("tool is not allowed by assistant.tools")
		}
	}

	result, err := e.tools[configGetToolName].Execute(ctx, req)
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(result.Payload, jsonv1.DefaultOptionsV1())
	if err != nil {
		return "", errors.New("could not encode configuration response")
	}
	return string(payload), nil
}

func toolResultCanBeTraced(toolName string) bool {
	return toolName != string(config.AssistantToolNameDeployTimelineGet) &&
		toolName != string(config.AssistantToolNameIncidentContextGet) &&
		toolName != string(config.AssistantToolNameServiceLogsGet) &&
		toolName != string(config.AssistantToolNameServiceTaskLogsGet) &&
		toolName != string(config.AssistantToolNameReleaseList) &&
		toolName != string(config.AssistantToolNameReleaseGet) &&
		toolName != string(config.AssistantToolNameDockerEventList) &&
		toolName != string(config.AssistantToolNameDockerEventGet) &&
		toolName != string(config.AssistantToolNameCronJobList) &&
		toolName != string(config.AssistantToolNameCronRunList) &&
		toolName != string(config.AssistantToolNameCronRunGet)
}

func decodeToolRequestPayload(payload any, requestShape any) (any, error) {
	if requestShape == nil {
		return payload, nil
	}

	requestType := reflect.TypeOf(requestShape)
	if requestType == nil {
		return payload, nil
	}

	if payload == nil {
		return reflect.Zero(requestType).Interface(), nil
	}

	if reflect.TypeOf(payload) == requestType {
		return payload, nil
	}

	decoded := reflect.New(requestType)

	switch raw := payload.(type) {
	case string:
		if strings.TrimSpace(raw) == "" {
			return reflect.Zero(requestType).Interface(), nil
		}

		if err := json.Unmarshal([]byte(raw), decoded.Interface(), json.RejectUnknownMembers(true)); err != nil {
			return nil, fmt.Errorf("decode payload: %w", err)
		}
	case []byte:
		if len(raw) == 0 {
			return reflect.Zero(requestType).Interface(), nil
		}

		if err := json.Unmarshal(raw, decoded.Interface(), json.RejectUnknownMembers(true)); err != nil {
			return nil, fmt.Errorf("decode payload: %w", err)
		}
	default:
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("encode payload: %w", err)
		}

		if err = json.Unmarshal(encoded, decoded.Interface(), json.RejectUnknownMembers(true)); err != nil {
			return nil, fmt.Errorf("decode payload: %w", err)
		}
	}

	return decoded.Elem().Interface(), nil
}
