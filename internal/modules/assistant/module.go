package assistant

import (
	"context"
	"fmt"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/configstore"
	"github.com/swarm-deploy/swarm-deploy/internal/githosting"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/llmprovider"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/postmortem"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	"github.com/swarm-deploy/swarm-deploy/internal/registry"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/logparser"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
)

// Module contains assistant services exposed to application entrypoints.
type Module struct {
	Service Assistant
}

// Container supplies dependencies required by the assistant module.
type Container interface {
	// GetStorage returns the shared database.
	GetStorage() storage.Database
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
	releases tools.ReleaseReader, profiles *usecase.ResourceProfiles, cronReader tools.CronReader,
) (*Module, error) {
	if !cfg.Spec.Assistant.Enabled {
		return &Module{Service: NewDisabledAssistant(localizer)}, nil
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
	db := cnt.GetStorage()
	artifactRepository := assistantrepository.NewArtifactRepository(db)
	embeddingRepository := assistantrepository.NewEmbeddingRepository(db)
	history := conversation.NewSQLHistoryStorage(db)
	modelProvider := llmprovider.NewOpenAI(
		cfg.Spec.Assistant.Model.OpenAI.BaseURL,
		string(cfg.Spec.Assistant.Model.OpenAI.APIToken.Content),
		cfg.Spec.Assistant.Model.OpenAI.OrganizationID,
		customPromptSuffix(cfg.Spec.Assistant.SystemPrompt),
	)
	postmortemService := initPostmortems(
		cfg.Spec.Assistant.Model,
		db,
		history,
		modelProvider,
		localizer,
		cnt.GetAggregationModule().IncidentDossier,
		nodeJournalAllowed(cfg.Spec.Assistant.Tools),
	)

	toolExecutor := initToolExecutor(
		cfg, cnt, selfHeal, imagePinner, hostingProviders,
		artifactRepository, postmortemService, releases, profiles, cronReader,
	)
	service, err := NewService(ctx, Config{
		Localizer:               localizer,
		SystemTimezone:          cfg.Spec.System.Timezone.Location(),
		Enabled:                 cfg.Spec.Assistant.Enabled,
		ModelName:               cfg.Spec.Assistant.Model.Name,
		EmbeddingModelName:      cfg.Spec.Assistant.Model.EmbeddingName,
		BaseURL:                 cfg.Spec.Assistant.Model.OpenAI.BaseURL,
		Temperature:             temperature,
		MaxTokens:               cfg.Spec.Assistant.Model.OpenAI.MaxTokens,
		ReasoningEffort:         cfg.Spec.Assistant.Model.OpenAI.ReasoningEffort,
		SystemPrompt:            cfg.Spec.Assistant.SystemPrompt,
		AllowedTools:            cfg.Spec.Assistant.Tools,
		ConversationInMemoryTTL: cfg.Spec.Assistant.Conversation.Storage.InMemory.TTL.Value,
		ConversationHistory:     history,
		Artifacts:               artifactRepository,
		Postmortems:             postmortemService,
		SyncPauses:              gitopsModule.SyncPauses,
		PrepareSelfHeal:         selfHeal.Prepare,
		PrepareImagePin:         imagePinner.Prepare,
	}, resourcesModule.ServiceStore, embeddingRepository, modelProvider, modelProvider, toolExecutor,
		eventModule.Dispatcher, cnt.GetMetrics().Assistant)
	if err != nil {
		return nil, err
	}
	toolExecutor.RegisterTargetResolveTool(
		resourcesModule.ServiceStore,
		gitopsModule.Store,
		cnt.GetConfigStore().Stacks,
		cnt.GetAlertManagementModule().Store,
		service.RAGSemanticFinder(),
	)

	err = eventModule.Dispatcher.Subscribe(
		events.TypeNameServiceCatalogUpdated, "assistant-rag-index", dispatcher.External(service.RAGIndexSubscriber()),
	)
	if err != nil {
		return nil, fmt.Errorf("subscribe assistant RAG index: %w", err)
	}

	return &Module{Service: service}, nil
}

func initToolExecutor(
	cfg *config.Config,
	cnt Container,
	selfHeal *usecase.ServiceSelfHealChanger,
	imagePinner *usecase.ServiceImagePinner,
	hostingProviders *githosting.ProviderManager,
	artifactRepository *assistantrepository.ArtifactRepository,
	postmortemService *postmortem.Service,
	releases tools.ReleaseReader,
	profiles *usecase.ResourceProfiles,
	cronReader tools.CronReader,
) *tools.Executor {
	swarmManagers := cnt.GetSwarm()
	var releaseReaders []tools.ReleaseReader
	if cfg.Spec.ReleaseManagement.Enabled {
		releaseReaders = append(releaseReaders, releases)
	}
	toolExecutor := tools.NewExecutor(
		cnt.GetResourcesModule(),
		cnt.GetClusterModule().NodeStore,
		cnt.GetGitOpsModule(),
		selfHeal,
		imagePinner,
		cnt.GetDeploymentsModule().Store,
		cnt.GetAlertManagementModule(),
		cnt.GetEventModule(),
		swarmManagers,
		cnt.GetTaskLogs(),
		cnt.GetRecommendationsModule().Store,
		registry.NewImageVersionResolver(swarmManagers.Images),
		hostingProviders,
		cnt.GetConfigStore().Stacks(),
		cnt.GetMetrics().MCP,
		cfg.Spec,
		cnt.GetClusterModule().Journal, optionalResourceProfileReader(profiles), cronReader,
		releaseReaders...,
	)
	toolExecutor.RegisterDeploymentTimelineTool(cnt.GetAggregationModule().DeploymentTimeline)
	toolExecutor.RegisterIncidentContextTool(cnt.GetAggregationModule().IncidentDossier)
	toolExecutor.RegisterArtifactTools(artifactRepository)
	toolExecutor.RegisterPostmortemTools(postmortemService)
	return toolExecutor
}

func initPostmortems(
	model config.AssistantModelSpec,
	db storage.Database,
	history conversation.HistoryStorage,
	provider llm.Completer,
	localizer *texts.Localizer,
	dossiers postmortem.DossierBuilder,
	allowNodeJournal bool,
) *postmortem.Service {
	return postmortem.NewService(
		assistantrepository.NewPostmortemRepository(db),
		history,
		postmortem.NewProviderGenerator(
			provider,
			model.Name,
			model.OpenAI.MaxTokens,
			model.OpenAI.ReasoningEffort,
			localizer.Text("prompt.reply_language"),
			postmortem.NewMarkdownRenderer(localizer.Text),
		),
		db,
		localizer.Text("result.postmortem_created"),
		postmortem.WithDossiers(dossiers, allowNodeJournal),
	)
}

func nodeJournalAllowed(allowedTools []string) bool {
	allowlist := config.NormalizeAssistantToolAllowlist(allowedTools)
	if len(allowlist) == 0 {
		return true
	}
	_, allowed := allowlist[string(config.AssistantToolNameDockerEventList)]
	return allowed
}

// optionalResourceProfileReader preserves a nil interface when Node Journal is disabled.
func optionalResourceProfileReader(profiles *usecase.ResourceProfiles) tools.ResourceProfileQuery {
	if profiles == nil {
		return nil
	}
	return profiles
}
