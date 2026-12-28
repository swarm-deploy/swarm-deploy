package tools

import (
	"context"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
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
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	gitx "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	resourcenetwork "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/network"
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

// Dependencies contains narrow collaborators used to assemble the assistant tool executor.
type Dependencies struct {
	// Services reads the current service metadata catalog.
	Services ServicesReader
	// Networks reads the current Docker network catalog.
	Networks resourcenetwork.Repository
	// Nodes reads the current Swarm node catalog.
	Nodes NodesReader
	// SwarmServices inspects and mutates Docker Swarm services.
	SwarmServices swarm.ServiceManager
	// SwarmPlugins reads Docker plugins.
	SwarmPlugins PluginReader
	// SwarmSecrets reads Docker secret metadata.
	SwarmSecrets swarm.SecretManager
	// Traces optionally reads safe distributed trace views via Trace Explorer.
	Traces TraceReader
	// TaskLogs reads and parses container task logs.
	TaskLogs *logparser.Service
	// GitRepository reads local Git checkout diagnostics, commits, and diffs.
	GitRepository gitx.Repository
	// GitOpsState reads persisted GitOps runtime state.
	GitOpsState modelstore.ReadStore
	// GitOpsDiffer computes semantic Compose diffs across commits.
	GitOpsDiffer CommitDiffer
	// SyncTrigger enqueues manual GitOps synchronization runs.
	SyncTrigger SyncTrigger
	// SyncPauses reads and updates Pause Sync policies.
	SyncPauses SyncPauseService
	// SelfHeal optionally enables self-heal GitOps proposal tools.
	SelfHeal *usecase.ServiceSelfHealChanger
	// ImagePinner optionally enables image-pin GitOps proposal tools.
	ImagePinner *usecase.ServiceImagePinner
	// Deployments reads persisted desired-state deployments and attempts.
	Deployments DeploymentStore
	// Alerts reads persisted alert incidents.
	Alerts AlertReader
	// EventHistory reads recent event history entries.
	EventHistory HistoryReader
	// EventDispatcher publishes audit and security events.
	EventDispatcher dispatcher.Dispatcher
	// Outbox reads durable Outbox delivery status.
	Outbox *outbox.Repository
	// Recommendations reads stored recommendations.
	Recommendations RecommendationsReader
	// ImageVersionResolver resolves current image versions in container registries.
	ImageVersionResolver ImageVersionResolver
	// HostingProviders resolves repository URLs to Git hosting providers.
	HostingProviders GitHostingProviderManager
	// Stacks returns configured GitOps stack definitions.
	Stacks func() []config.StackSpec
	// Metrics records tool execution metrics.
	Metrics metrics.MCP
	// Spec provides running swarm-deploy configuration for date, diagnostics, and config inspection tools.
	Spec config.Spec
	// Journal optionally enables Docker event inspection tools when Node Journal is configured.
	Journal DockerEventReader
	// Profiles optionally enables resource profile tools when Node Journal metrics are configured.
	Profiles ResourceProfileQuery
	// StorageProfiles optionally enables storage inspection tools when Node Journal is configured.
	StorageProfiles *usecase.Storage
	// Cron optionally enables read-only Cron Controller inspection tools when cron.endpoint is configured.
	Cron CronReader
	// CronLauncher optionally enables manual Cron job launch tools when cron.endpoint is configured.
	CronLauncher CronLauncher
	// Releases optionally enables release catalog tools when Release Management is enabled.
	Releases ReleaseReader
	// DeploymentTimeline optionally enables the deployment timeline projection tool.
	DeploymentTimeline DeploymentTimelineBuilder
	// IncidentDossier optionally enables the correlated incident dossier tool.
	IncidentDossier IncidentDossierBuilder
	// Artifacts optionally enables the durable artifact search tool.
	Artifacts assistantdomain.ArtifactRepository
	// Postmortems optionally enables postmortem search, inspection, and generation tools.
	Postmortems PostmortemService
	// SemanticServiceFinder optionally backs target_resolve with RAG semantic lookup.
	SemanticServiceFinder SemanticServiceFinder
}

// Executor provides built-in assistant tools.
type Executor struct {
	tools               map[string]routing.Tool
	definitions         []routing.ToolDefinition
	requests            map[string]any
	metrics             metrics.MCP
	tracer              trace.Tracer
	configToolAllowlist map[string]struct{}
}

// NewExecutor creates an assistant tool executor from narrow collaborator dependencies.
func NewExecutor(deps Dependencies) *Executor {
	allowed := config.NormalizeAssistantToolAllowlist(deps.Spec.Assistant.Tools)
	var stacks []config.StackSpec
	if deps.Stacks != nil {
		stacks = deps.Stacks()
	}
	_, allowDetails := allowed[string(config.AssistantToolNameTraceGet)]
	linkTraces := deps.Traces != nil && (len(allowed) == 0 || allowDetails)
	serviceLogs, taskLogs := NewGetServiceLogs(deps.SwarmServices), NewGetTaskLogs(deps.TaskLogs)
	serviceLogs.linkTraces, taskLogs.linkTraces = linkTraces, linkTraces
	toolComponents := []routing.Tool{
		NewListHistoryEvents(deps.EventHistory),
		NewAlertList(deps.Alerts),
		NewAlertGet(deps.Alerts),
		NewDeploymentList(deps.Deployments),
		NewDeploymentGet(deps.Deployments),
		NewSyncPauseGet(deps.SyncPauses),
		NewSyncPauseSet(deps.SyncPauses),
		NewSyncPauseResume(deps.SyncPauses),
		NewSync(deps.SyncTrigger),
		NewListNodes(deps.Nodes),
		NewDockerNetworkList(deps.Networks),
		NewDockerPluginList(deps.SwarmPlugins),
		NewDockerSecretList(deps.SwarmSecrets),
		NewServiceList(deps.Services),
		serviceLogs,
		NewListServiceTasks(deps.SwarmServices),
		taskLogs,
		NewGetServiceSpec(deps.SwarmServices),
		NewServiceHealthGet(deps.SwarmServices, deps.Nodes, deps.Alerts, deps.Deployments),
		NewDNSNameResolve(),
		NewTLSCertificateCheck(),
		NewPingWebRoutes(deps.Services),
		NewGetDependencyGraph(deps.Services),
		NewRecommendationList(deps.Recommendations),
		NewSetServiceReplicas(deps.SwarmServices, deps.EventDispatcher),
		NewRestartService(deps.SwarmServices, deps.EventDispatcher),
		NewGetActualImageVersion(deps.ImageVersionResolver),
		NewGitRepositoryDiagnostics(
			deps.GitRepository, deps.GitOpsState, deps.Alerts, deps.Spec.GitOps.Git.Repository,
		),
		NewListGitCommits(deps.GitRepository),
		NewGitCommitDiff(deps.GitRepository, stacks, deps.GitOpsDiffer),
		NewGetExternalRepositoryLatestRelease(deps.HostingProviders),
		NewDate(deps.Spec.System.Timezone.Location()),
		NewSelfMetricsList(prometheus.DefaultGatherer, selfMetricsNamePrefix),
		NewOutboxStatusGet(deps.Outbox),
		NewReportPromptInjection(deps.EventDispatcher),
		NewTargetResolve(deps.Services, deps.GitOpsState, deps.Stacks, deps.Alerts, deps.SemanticServiceFinder),
	}
	toolComponents = appendOptionalTools(toolComponents, deps, allowed)
	toolComponents = append(toolComponents, newSwarmDeployConfigGet(deps.Spec, allowed, toolComponents))

	toolsMap := make(map[string]routing.Tool, len(toolComponents))
	requests := make(map[string]any, len(toolComponents))
	definitions := make([]routing.ToolDefinition, 0, len(toolComponents))

	for _, tool := range toolComponents {
		definition := tool.Definition()
		toolName := string(definition.Name)
		toolsMap[toolName] = tool
		requests[toolName] = definition.Request
		definitions = append(definitions, definition)
	}

	return &Executor{
		tools:               toolsMap,
		definitions:         definitions,
		requests:            requests,
		metrics:             deps.Metrics,
		tracer:              otel.Tracer("github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"),
		configToolAllowlist: allowed,
	}
}

func appendOptionalTools(
	components []routing.Tool, deps Dependencies, allowed map[string]struct{},
) []routing.Tool {
	components = append(components, resourceProfileTools(deps.Profiles)...)
	if deps.StorageProfiles != nil {
		components = appendAllowedReadTools(components, storageTools(deps.StorageProfiles), allowed)
	}
	if deps.Traces != nil {
		components = appendAllowedReadTools(components, newTraceTools(deps.Traces), allowed)
	}
	if deps.Cron != nil {
		components = appendAllowedReadTools(components, newCronTools(deps.Cron), allowed)
	}
	if deps.CronLauncher != nil {
		components = append(components, newCronJobStart(deps.CronLauncher))
	}
	if deps.Journal != nil {
		components = append(
			components, NewDockerEventList(deps.Journal, time.Now, deps.Services), NewDockerEventGet(deps.Journal),
		)
	}
	if deps.Releases != nil {
		components = append(components, NewReleaseList(deps.Releases), NewReleaseGet(deps.Releases))
	}
	if deps.DeploymentTimeline != nil {
		components = append(components, NewDeploymentTimelineGet(deps.DeploymentTimeline))
	}
	if deps.IncidentDossier != nil {
		components = append(
			components, NewIncidentContextGet(deps.IncidentDossier, nodeJournalAllowedInSet(allowed)),
		)
	}
	if deps.Artifacts != nil {
		components = append(components, NewArtifactSearch(deps.Artifacts))
	}
	if deps.Postmortems != nil {
		components = append(
			components,
			NewPostmortemSearch(deps.Postmortems),
			NewPostmortemGet(deps.Postmortems),
			NewPostmortemGenerate(deps.Postmortems),
		)
	}
	if deps.SelfHeal != nil {
		components = append(components,
			&serviceSelfHeal{
				name:           config.AssistantToolNameServiceSelfHealEnable,
				desiredEnabled: true,
				publish:        deps.SelfHeal.Publish,
			},
			&serviceSelfHeal{
				name:           config.AssistantToolNameServiceSelfHealDisable,
				desiredEnabled: false,
				publish:        deps.SelfHeal.Publish,
			},
		)
	}
	if deps.ImagePinner != nil {
		components = append(components, &serviceImagePin{publish: deps.ImagePinner.Publish})
	}
	return components
}

func appendAllowedReadTools(
	components, candidates []routing.Tool, allowed map[string]struct{},
) []routing.Tool {
	for _, tool := range candidates {
		name := string(tool.Definition().Name)
		if _, ok := allowed[name]; len(allowed) == 0 || ok {
			components = append(components, tool)
		}
	}
	return components
}

// NodeJournalAllowed reports whether the configured assistant tool allowlist permits Node Journal reads.
func NodeJournalAllowed(allowedTools []string) bool {
	return nodeJournalAllowedInSet(config.NormalizeAssistantToolAllowlist(allowedTools))
}

func nodeJournalAllowedInSet(allowlist map[string]struct{}) bool {
	if len(allowlist) == 0 {
		return true
	}
	_, allowed := allowlist[string(config.AssistantToolNameDockerEventList)]
	return allowed
}

// DeploymentGetAllowed reports whether the assistant can inspect a selected deployment attempt.
func (e *Executor) DeploymentGetAllowed() bool {
	_, allowed := e.configToolAllowlist[string(config.AssistantToolNameDeploymentGet)]
	return len(e.configToolAllowlist) == 0 || allowed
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
) (string, assistantdomain.TokenUsage, error) {
	if req.ToolName == configGetToolName {
		encoded, err := e.executeConfigGet(ctx, req)
		return encoded, assistantdomain.TokenUsage{}, err
	}

	raw, _ := req.Payload.(string)
	traceRead := config.IsTraceTool(req.ToolName)
	if traceRead {
		raw = ""
	}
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

		return "", assistantdomain.TokenUsage{}, fmt.Errorf("unknown tool %q", req.ToolName)
	}

	span.SetAttributes(tracing.GenAIToolDescription.String(tool.Definition().Description))

	decodedPayload, err := decodeToolRequestPayload(req.Payload, e.requests[req.ToolName])
	if err != nil {
		if traceRead {
			err = errors.New("invalid trace tool arguments")
		}
		tracing.FailSpan(span, fmt.Errorf("failed to decode payload: %w", err))

		return "", assistantdomain.TokenUsage{}, fmt.Errorf("decode %q request payload: %w", req.ToolName, err)
	}
	req.Payload = decodedPayload

	if !traceRead {
		slog.InfoContext(ctx, "[assistant-tool] executing tool",
			slog.String("tool.name", req.ToolName),
			slog.Any("request", req.Payload),
		)
	}

	result, err := tool.Execute(ctx, req)
	if err != nil {
		tracing.FailSpan(span, fmt.Errorf("failed to execute tool: %w", err))

		return "", result.Usage, err
	}

	encoded, err := encodeToolResult(result.Payload)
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

// Keep the exact UTF-8 bytes budgeted by Trace Explorer, including non-ASCII text.
func encodeToolResult(payload any) ([]byte, error) {
	if body, ok := payload.(jsontext.Value); ok {
		if body.Kind() != '{' || !body.IsValid() {
			return nil, errors.New("invalid JSON result")
		}
		return body, nil
	}
	return json.Marshal(payload, jsonv1.DefaultOptionsV1())
}

func toolResultCanBeTraced(toolName string) bool {
	return !config.IsTraceTool(toolName) && toolName != string(config.AssistantToolNameDeployTimelineGet) &&
		toolName != string(config.AssistantToolNameIncidentContextGet) &&
		toolName != string(config.AssistantToolNameServiceLogsGet) &&
		toolName != string(config.AssistantToolNameServiceTaskLogsGet) &&
		toolName != string(config.AssistantToolNameReleaseList) &&
		toolName != string(config.AssistantToolNameReleaseGet) &&
		toolName != string(config.AssistantToolNameDockerEventList) &&
		toolName != string(config.AssistantToolNameDockerEventGet) &&
		toolName != string(config.AssistantToolNameClusterStorageOverviewGet) &&
		toolName != string(config.AssistantToolNameClusterNodeStorageGet) &&
		toolName != string(config.AssistantToolNameClusterVolumeProfileGet) &&
		toolName != string(config.AssistantToolNameClusterUnusedVolumeList) &&
		toolName != string(config.AssistantToolNameCronJobList) &&
		toolName != string(config.AssistantToolNameCronRunList) &&
		toolName != string(config.AssistantToolNameCronRunGet) &&
		toolName != string(config.AssistantToolNameCronJobStart)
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

	options := json.RejectUnknownMembers(true)
	switch requestShape.(type) {
	case traceServiceList, traceOperationList, assistantdomain.TraceSearch, assistantdomain.TraceRead:
		options = traceRequestOptions
	}
	decoded := reflect.New(requestType)

	switch raw := payload.(type) {
	case string:
		if strings.TrimSpace(raw) == "" {
			return reflect.Zero(requestType).Interface(), nil
		}

		if err := json.Unmarshal([]byte(raw), decoded.Interface(), options); err != nil {
			return nil, fmt.Errorf("decode payload: %w", err)
		}
	case []byte:
		if len(raw) == 0 {
			return reflect.Zero(requestType).Interface(), nil
		}

		if err := json.Unmarshal(raw, decoded.Interface(), options); err != nil {
			return nil, fmt.Errorf("decode payload: %w", err)
		}
	default:
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("encode payload: %w", err)
		}

		if err = json.Unmarshal(encoded, decoded.Interface(), options); err != nil {
			return nil, fmt.Errorf("decode payload: %w", err)
		}
	}

	return decoded.Elem().Interface(), nil
}
