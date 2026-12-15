package handlers

import (
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	crondomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/history"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/controller"
	gitx "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/syncpause"
	recommendationstore "github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/infrastructure/repository"
	resourcenetwork "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/network"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secretmanager"
	secretstore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secretservice"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/logparser"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
)

type handler struct {
	deployments *deploymentstore.Store
	generated.UnimplementedHandler
	webLinks         weblinks.Router
	uiConfig         config.WebUISpec
	cron             crondomain.Client
	cronEnabled      bool
	stackProvider    config.StackProvider
	stateStore       modelstore.ReadStore
	syncPauses       *syncpause.Service
	control          *controller.Controller
	serviceInspector swarm.ServiceManager
	eventDispatcher  dispatcher.Dispatcher
	taskLogs         *logparser.Service
	secrets          secretstore.Store
	secretRelations  *secretservice.Resolver
	secretManagers   *secretmanager.Domain
	networks         resourcenetwork.Repository
	liveNetworks     swarm.NetworkManager
	dockerSecrets    swarm.SecretManager
	dockerConfigs    swarm.ConfigManager
	nodeManager      swarm.NodeManager
	history          history.Repository
	services         servicestore.Store
	nodes            clusterdomain.NodeRepository
	journal          clusterdomain.JournalReader
	profiles         *usecase.ResourceProfiles
	recommendations  recommendationstore.Store
	alerts           alertdomain.Store
	assistant        assistant.Assistant
	assistantTexts   *texts.Localizer
	git              gitx.Repository
}

var _ generated.Handler = (*handler)(nil)
var _ generated.RawHandler = (*handler)(nil)

func New(
	webConfig config.WebSpec,
	cron crondomain.Client,
	cronEnabled bool,
	stackProvider config.StackProvider,
	stateStore modelstore.ReadStore,
	syncPauses *syncpause.Service,
	control *controller.Controller,
	gitRepository gitx.Repository,
	swarmService *swarm.Swarm,
	history history.Repository,
	services servicestore.Store,
	nodes clusterdomain.NodeRepository,
	journal clusterdomain.JournalReader,
	networks resourcenetwork.Repository,
	secrets secretstore.Store,
	secretManagers *secretmanager.Domain,
	recommendations recommendationstore.Store,
	alerts alertdomain.Store,
	assistantService assistant.Assistant,
	assistantTexts *texts.Localizer,
	deployments *deploymentstore.Store,
	taskLogs *logparser.Service,
	eventDispatcher dispatcher.Dispatcher,
	profiles *usecase.ResourceProfiles,
) *handler {
	return &handler{deployments: deployments,
		uiConfig:         webConfig.UI,
		webLinks:         weblinks.NewRouter(webConfig.Origin, webConfig.BasePath),
		cron:             cron,
		cronEnabled:      cronEnabled,
		stackProvider:    stackProvider,
		stateStore:       stateStore,
		syncPauses:       syncPauses,
		control:          control,
		serviceInspector: swarmService.Services,
		taskLogs:         taskLogs,
		eventDispatcher:  eventDispatcher,
		secrets:          secrets,
		secretRelations:  secretservice.NewResolver(services, secrets),
		secretManagers:   secretManagers,
		networks:         networks,
		liveNetworks:     swarmService.Networks,
		dockerSecrets:    swarmService.Secrets,
		dockerConfigs:    swarmService.Configs,
		nodeManager:      swarmService.Nodes,
		history:          history,
		services:         services,
		nodes:            nodes,
		journal:          journal,
		profiles:         profiles,
		recommendations:  recommendations,
		alerts:           alerts,
		assistant:        assistantService,
		assistantTexts:   assistantTexts,
		git:              gitRepository,
	}
}
