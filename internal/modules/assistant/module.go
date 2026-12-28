package assistant

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/configstore"
	"github.com/swarm-deploy/swarm-deploy/internal/githosting"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/chat"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/messagecontext"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/postmortem"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/rag"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/llmprovider"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/traceexplorer"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster"
	crondomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/registry"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/logparser"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	"go.opentelemetry.io/otel"
)

// State describes the outcome of assistant initialization for the process lifetime.
type State string

const (
	StateDisabled    State = "disabled"
	StateAvailable   State = "available"
	StateUnavailable State = "unavailable"

	ragSubscription = "assistant-rag-index"
)

// Module contains assistant services exposed to application entrypoints.
type Module struct {
	// State determines whether entrypoints can call Service.
	State State
	// Service is absent when dedicated storage could not be initialized.
	Service Assistant
	// CanExplainDeployment enables the UI action that requires deployment_get.
	CanExplainDeployment bool
	traces               *traceexplorer.Client
}

// Close releases the optional trace connection at shutdown.
func (m *Module) Close() error {
	if m.traces != nil {
		return m.traces.Close()
	}
	return nil
}

// Container supplies dependencies required by the assistant module.
type Container interface {
	// GetAssistantStorage returns the database for assistant-owned persistence.
	GetAssistantStorage() (db storage.Database, dedicated bool, err error)
	GetMetrics() *metrics.Group
	GetSwarm() *swarm.Swarm
	// GetTaskLogs returns the shared task log parsing and filtering service.
	GetTaskLogs() *logparser.Service
	GetEventModule() *event.Module
	// GetConfigStore returns the shared runtime configuration store.
	GetConfigStore() *configstore.ConfigStore
	GetResourcesModule() *resources.Module
	// GetClusterModule returns the initialized cluster module.
	GetClusterModule() *cluster.Module
	// GetAggregationModule returns shared read-only projections.
	GetAggregationModule() *aggregation.Module
	// GetDeploymentsModule returns deployment persistence and execution infrastructure.
	GetDeploymentsModule() *deployments.Module
	GetGitOpsModule() *gitops.Module
	GetRecommendationsModule() *recommendations.Module
	// GetAlertManagementModule returns the initialized Alert Management module.
	GetAlertManagementModule() *alertmanagement.Module
}

// InitModule initializes the assistant and its built-in tools.
func InitModule(
	ctx context.Context, cfg *config.Config, cnt Container, localizer *texts.Localizer,
	selfHeal *usecase.ServiceSelfHealChanger, imagePinner *usecase.ServiceImagePinner,
	releases tools.ReleaseReader, profiles *usecase.ResourceProfiles,
	storageProfiles *usecase.Storage, cronLauncher crondomain.Launcher,
) (*Module, error) {
	if !cfg.Spec.Assistant.Enabled {
		return &Module{State: StateDisabled, Service: NewDisabledAssistant(localizer)}, nil
	}

	temperature, err := cfg.Spec.Assistant.Model.OpenAI.ResolveTemperature()
	if err != nil {
		return nil, fmt.Errorf("resolve assistant temperature: %w", err)
	}

	hostingProviders, err := githosting.NewProviderManager(cfg.Spec.Hostings)
	if err != nil {
		return nil, fmt.Errorf("build hosting providers: %w", err)
	}

	resourcesModule := cnt.GetResourcesModule()
	gitopsModule := cnt.GetGitOpsModule()
	eventModule := cnt.GetEventModule()
	db, dedicated, err := cnt.GetAssistantStorage()
	if err != nil {
		return unavailableModule(ctx, eventModule.Dispatcher, err)
	}
	artifactRepository := assistantrepository.NewArtifactRepository(db)
	embeddingRepository := assistantrepository.NewEmbeddingRepository(db)
	history := assistantrepository.NewConversationHistoryRepository(db)
	modelProvider := llmprovider.NewOpenAI(
		cfg.Spec.Assistant.Model.OpenAI.BaseURL,
		string(cfg.Spec.Assistant.Model.OpenAI.APIToken.Content),
		cfg.Spec.Assistant.Model.OpenAI.OrganizationID,
		engine.CustomPromptSuffix(cfg.Spec.Assistant.SystemPrompt),
	)
	ragBundle, err := initRAG(
		ctx, resourcesModule.ServiceStore, embeddingRepository, modelProvider, dedicated,
		cfg.Spec.Assistant.Model.EmbeddingName, cfg.Spec.Assistant.Model.OpenAI.BaseURL, cnt.GetMetrics().Assistant,
	)
	if err != nil {
		if dedicated && ctx.Err() == nil && errors.Is(err, rag.ErrCacheRead) {
			return unavailableModule(ctx, eventModule.Dispatcher, err)
		}
		return nil, err
	}
	postmortemService, err := initPostmortems(
		cfg.Spec.Assistant.Model, db, history, modelProvider, localizer,
		cnt.GetAggregationModule().IncidentDossier, tools.NodeJournalAllowed(cfg.Spec.Assistant.Tools),
	)
	if err != nil {
		return nil, err
	}

	var (
		cronReader   tools.CronReader
		cronToolExec tools.CronLauncher
		cronOps      crondomain.Reader
	)
	if cronLauncher != nil {
		cronReader = cronLauncher
		cronToolExec = cronLauncher
		cronOps = cronLauncher
	}
	ttl := cfg.Spec.Assistant.Conversation.Storage.InMemory.TTL.Value
	conversationStorage := assistantrepository.NewInMemoryConversationStorage(ttl, chat.MaxConversationTurns)
	chatRenderer, err := chat.NewMarkdownRenderer(localizer.Text, cfg.Spec.System.Timezone.Location(),
		weblinks.NewRouter(cfg.Spec.Web.Origin, cfg.Spec.Web.BasePath))
	if err != nil {
		return nil, fmt.Errorf("initialize chat template: %w", err)
	}
	mod := &Module{State: StateAvailable}
	toolExecutor, err := mod.initToolExecutor(
		cfg, cnt, selfHeal, imagePinner, hostingProviders, artifactRepository, postmortemService, releases,
		profiles, storageProfiles, cronReader, cronToolExec, ragBundle.finder,
	)
	if err != nil {
		return nil, err
	}
	mod.Service = chat.NewService(chat.Config{
		MessageContexts:         newMessageContextValidator(),
		MarkdownRenderer:        chatRenderer,
		Localizer:               localizer,
		SystemTimezone:          cfg.Spec.System.Timezone.Location(),
		Enabled:                 cfg.Spec.Assistant.Enabled,
		ModelName:               cfg.Spec.Assistant.Model.Name,
		Temperature:             temperature,
		MaxTokens:               cfg.Spec.Assistant.Model.OpenAI.MaxTokens,
		ReasoningEffort:         cfg.Spec.Assistant.Model.OpenAI.ReasoningEffort,
		SystemPrompt:            cfg.Spec.Assistant.SystemPrompt,
		AllowedTools:            cfg.Spec.Assistant.Tools,
		ConversationInMemoryTTL: ttl,
		ConversationHistory:     history,
		Artifacts:               artifactRepository,
		Postmortems:             postmortemService,
		SyncPauses:              gitopsModule.SyncPauses,
		PrepareSelfHeal:         selfHeal.Prepare,
		PrepareImagePin:         imagePinner.Prepare,
		CronJobs:                cronOps,
	}, conversationStorage, resourcesModule.ServiceStore, modelProvider, toolExecutor,
		eventModule.Dispatcher, cnt.GetMetrics().Assistant)

	mod.CanExplainDeployment = toolExecutor.DeploymentGetAllowed()
	if _, err = moduleWithIndex(eventModule.Dispatcher, mod, dispatcher.External(ragBundle.subscriber)); err != nil {
		return nil, errors.Join(err, mod.Close())
	}
	return mod, nil
}

func newMessageContextValidator() *messagecontext.MessageContextValidator {
	return messagecontext.NewMessageContextValidator(
		otel.Tracer("github.com/swarm-deploy/swarm-deploy/internal/modules/assistant"),
		messagecontext.LimitRule{}, messagecontext.ReferencesRule{}, messagecontext.DuplicatesRule{},
	)
}

func moduleWithIndex(bus dispatcher.Dispatcher, mod *Module, index dispatcher.Subscriber) (*Module, error) {
	if err := bus.Subscribe(events.TypeNameServiceCatalogUpdated, ragSubscription, index); err != nil {
		return nil, fmt.Errorf("subscribe assistant RAG index: %w", err)
	}
	return mod, nil
}

// The index is derived from the durable catalog. Acknowledge even pre-existing
// deliveries under the original ID. Restore checks the latest catalog on restart.
type unavailableIndex struct{}

func (unavailableIndex) Handle(context.Context, events.Envelope) error { return nil }

func unavailableModule(ctx context.Context, bus dispatcher.Dispatcher, cause error) (*Module, error) {
	slog.ErrorContext(ctx, "[assistant] dedicated storage unavailable, restart after repairing the database",
		slog.Any("err", cause))
	return moduleWithIndex(bus, &Module{State: StateUnavailable}, unavailableIndex{})
}

type ragComponents struct {
	retriever  *rag.Retriever
	subscriber *rag.IndexSubscriber
	finder     tools.SemanticServiceFinder
}

func initRAG(
	ctx context.Context,
	store rag.ServiceStore,
	embeddingRepository domain.EmbeddingRepository,
	embedder domain.Embedder,
	dedicated bool,
	embeddingModelName string,
	baseURL string,
	observer rag.Observer,
) (*ragComponents, error) {
	modelName := strings.TrimSpace(embeddingModelName)
	index := rag.NewIndex()
	restorer := rag.NewIndexRestorer(store, embeddingRepository, modelName, baseURL, index, observer)
	if err := restorer.Restore(ctx); err != nil {
		return nil, err
	}
	retriever := rag.NewRetriever(store, embedder, modelName, index, observer)
	subscriber := rag.NewIndexSubscriber(
		store, embedder, modelName, baseURL, index, embeddingRepository, observer,
	)
	if dedicated && restorer.NeedsReconciliation() {
		subscriber.ReconcileOnNextUpdate()
	}
	return &ragComponents{
		retriever:  retriever,
		subscriber: subscriber,
		finder:     ragSemanticFinder{retriever: retriever},
	}, nil
}

type ragSemanticFinder struct {
	retriever *rag.Retriever
}

func (f ragSemanticFinder) FindServices(
	ctx context.Context, query string,
) ([]servicedomain.Info, domain.TokenUsage, error) {
	if f.retriever == nil {
		return nil, domain.TokenUsage{}, nil
	}
	plan, usage, err := f.retriever.Plan(ctx, query)
	tokenUsage := usage
	if err != nil {
		return nil, tokenUsage, err
	}
	var services []servicedomain.Info
	switch plan.Branch() {
	case rag.RetrievalPlanBranchSemantic:
		services, err = f.retriever.RetrieveSemantic(plan)
	case rag.RetrievalPlanBranchLexical:
		services, err = f.retriever.RetrieveLexical(plan)
	default:
		return nil, tokenUsage, nil
	}
	return services, tokenUsage, err
}

func (m *Module) initToolExecutor(
	cfg *config.Config,
	cnt Container,
	selfHeal *usecase.ServiceSelfHealChanger,
	imagePinner *usecase.ServiceImagePinner,
	hostingProviders *githosting.ProviderManager,
	artifactRepository *assistantrepository.ArtifactRepository,
	postmortemService *postmortem.Service,
	releases tools.ReleaseReader,
	profiles *usecase.ResourceProfiles,
	storageProfiles *usecase.Storage,
	cronReader tools.CronReader,
	cronLauncher tools.CronLauncher,
	semanticFinder tools.SemanticServiceFinder,
) (*tools.Executor, error) {
	var traces tools.TraceReader
	if endpoint := cfg.Spec.Integrations.TraceExplorer.Endpoint; endpoint != "" {
		client, err := traceexplorer.NewClient(endpoint)
		if err != nil {
			return nil, err
		}
		m.traces = client
		traces = client
	}
	swarmManagers := cnt.GetSwarm()
	resourcesModule := cnt.GetResourcesModule()
	gitopsModule := cnt.GetGitOpsModule()
	eventModule := cnt.GetEventModule()
	clusterModule := cnt.GetClusterModule()
	aggregationModule := cnt.GetAggregationModule()

	var releaseReader tools.ReleaseReader
	if cfg.Spec.ReleaseManagement.Enabled {
		releaseReader = releases
	}

	return tools.NewExecutor(tools.Dependencies{
		Services:              resourcesModule.ServiceStore,
		Networks:              resourcesModule.NetworkStore,
		Nodes:                 clusterModule.NodeStore,
		SwarmServices:         swarmManagers.Services,
		SwarmPlugins:          swarmManagers.Plugins,
		SwarmSecrets:          swarmManagers.Secrets,
		TaskLogs:              cnt.GetTaskLogs(),
		Traces:                traces,
		GitRepository:         gitopsModule.GitRepository,
		GitOpsState:           gitopsModule.Store,
		GitOpsDiffer:          gitopsModule.Differ,
		SyncTrigger:           gitopsModule.Controller,
		SyncPauses:            gitopsModule.SyncPauses,
		SelfHeal:              selfHeal,
		ImagePinner:           imagePinner,
		Deployments:           cnt.GetDeploymentsModule().Store,
		Alerts:                cnt.GetAlertManagementModule().Store,
		EventHistory:          eventModule.History,
		EventDispatcher:       eventModule.Dispatcher,
		Outbox:                eventModule.Outbox,
		Recommendations:       cnt.GetRecommendationsModule().Store,
		ImageVersionResolver:  registry.NewImageVersionResolver(swarmManagers.Images),
		HostingProviders:      hostingProviders,
		Stacks:                cnt.GetConfigStore().Stacks,
		Metrics:               cnt.GetMetrics().MCP,
		Spec:                  cfg.Spec,
		Journal:               clusterModule.Journal,
		Profiles:              optionalResourceProfileReader(profiles),
		StorageProfiles:       storageProfiles,
		Cron:                  cronReader,
		CronLauncher:          cronLauncher,
		Releases:              releaseReader,
		DeploymentTimeline:    aggregationModule.DeploymentTimeline,
		IncidentDossier:       aggregationModule.IncidentDossier,
		Artifacts:             artifactRepository,
		Postmortems:           postmortemService,
		SemanticServiceFinder: semanticFinder,
	}), nil
}

func initPostmortems(
	model config.AssistantModelSpec,
	db storage.Database,
	history domain.ConversationHistoryRepository,
	provider domain.Completer,
	localizer *texts.Localizer,
	dossiers postmortem.DossierBuilder,
	allowNodeJournal bool,
) (*postmortem.Service, error) {
	renderer, err := postmortem.NewMarkdownRenderer(localizer.Text)
	if err != nil {
		return nil, fmt.Errorf("initialize postmortem template: %w", err)
	}
	return postmortem.NewService(
		assistantrepository.NewPostmortemRepository(db),
		history,
		postmortem.NewProviderGenerator(
			provider,
			model.Name,
			model.OpenAI.MaxTokens,
			model.OpenAI.ReasoningEffort,
			localizer.Text("prompt.reply_language"),
			renderer,
		),
		db,
		localizer.Text("result.postmortem_created"),
		postmortem.WithDossiers(dossiers, allowNodeJournal),
	), nil
}

// optionalResourceProfileReader preserves a nil interface when Node Journal is disabled.
func optionalResourceProfileReader(profiles *usecase.ResourceProfiles) tools.ResourceProfileQuery {
	if profiles == nil {
		return nil
	}
	return profiles
}
