package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	entrypoint "github.com/artarts36/go-entrypoint"
	"github.com/cappuccinotm/slogx"
	"github.com/cappuccinotm/slogx/slogm"
	"github.com/docker/docker/client"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/configstore"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/healthserver"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/sd"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webhookserver"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/aggregation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/logx"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops"
	gitx "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/imagepin"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/selfheal"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/notifications"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/releasemanagement"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/buildinfo"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/fs"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/logparser"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

const shutdownTimeout = 30 * time.Second

var (
	Version   = "0.1.0"
	BuildDate = "2026-05-26 23:51:00"
)

var modules = []module{
	{
		Name: "event",
		Initialize: func(ctx context.Context, cfg *config.Config, cnt *container) error {
			enrichUser := cfg.Spec.Web.Security.Authentication.Strategy() != config.AuthenticationStrategyNone
			mod, err := event.InitModule(cfg.Spec.Event.History.Capacity, enrichUser, cnt)
			cnt.Event = mod
			if err != nil {
				return err
			}
			cnt.ConfigStore = configstore.New(cfg, mod.Dispatcher)
			return prometheus.Register(mod.Bus)
		},
	},
	{
		Name: "alert-management",
		Initialize: func(ctx context.Context, cfg *config.Config, cnt *container) error {
			mod, err := alertmanagement.InitModule(ctx, cfg, cnt)
			cnt.AlertManagement = mod
			return err
		},
	},
	{
		Name: "deployments",
		Initialize: func(ctx context.Context, cfg *config.Config, cnt *container) error {
			mod, err := deployments.InitModule(ctx, deploymentModuleConfig(cfg), cnt)
			cnt.Deployments = mod
			return err
		},
	},
	{
		Name: "release-management",
		Initialize: func(ctx context.Context, cfg *config.Config, cnt *container) error {
			mod, err := releasemanagement.InitModule(ctx, cfg, cnt)
			cnt.ReleaseManagement = mod
			return err
		},
	},
	{
		Name: "notifications",
		Initialize: func(ctx context.Context, cfg *config.Config, cnt *container) error {
			return notifications.InitModule(
				ctx, cfg.Spec.Notifications, cfg.Spec.Web.Origin, cfg.Spec.Web.BasePath, cfg.Spec.System.Language,
				cnt.Event.Dispatcher, cnt.Event.Outbox, cnt.GetStorage(), notifications.ReleaseEnrichment{
					Enabled: cfg.Spec.ReleaseManagement.Enabled, Deployments: cnt.Deployments.Store,
				},
			)
		},
	},
	{
		Name: "cluster",
		Initialize: func(_ context.Context, cfg *config.Config, cnt *container) error {
			mod, err := cluster.InitModule(cfg.Spec.Cluster, cnt)
			cnt.Cluster = mod
			return err
		},
	},
	{
		Name: "resources",
		Initialize: func(ctx context.Context, cfg *config.Config, cnt *container) error {
			mod, err := resources.InitModule(ctx, cfg, cnt)
			cnt.Resources = mod
			return err
		},
	},
	{
		Name: "recommendations",
		Initialize: func(ctx context.Context, cfg *config.Config, cnt *container) error {
			mod, err := recommendations.InitModule(ctx, cfg, cnt)
			cnt.Recommendations = mod
			return err
		},
	},
	{
		Name: "gitops",
		Initialize: func(ctx context.Context, cfg *config.Config, cnt *container) error {
			mod, err := gitops.InitModule(ctx, cfg, cnt)
			cnt.GitOps = mod
			return err
		},
	},
	{
		Name: "aggregation",
		Initialize: func(_ context.Context, _ *config.Config, cnt *container) error {
			cnt.Aggregation = aggregation.NewModule(
				cnt.Deployments.Store, cnt.AlertManagement.Store, cnt.GitOps.GitRepository, cnt.Cluster.Journal,
			)
			return nil
		},
	},
	{
		Name:       "usecases",
		Initialize: initializeUseCases,
	},
	{
		Name: "cron",
		Initialize: func(_ context.Context, cfg *config.Config, cnt *container) error {
			mod, err := cron.InitModule(cfg.Spec.Cron)
			cnt.Cron = mod
			return err
		},
	},
	{
		Name: "assistant",
		Initialize: func(ctx context.Context, cfg *config.Config, cnt *container) error {
			mod, err := assistant.InitModule(
				ctx, cfg, cnt, cnt.AssistantTexts, cnt.ServiceSelfHealChanger, cnt.ServiceImagePinner,
				cnt.ReleaseManagement.Store, cnt.ResourceProfiles, cnt.StorageProfiles, cnt.Cron.Launcher,
			)
			if err != nil {
				return err
			}
			cnt.Assistant = mod
			cnt.Metrics.Assistant.SetAvailable(mod.State == assistant.StateAvailable)
			return nil
		},
	},
}

func deploymentModuleConfig(cfg *config.Config) deployments.ModuleConfig {
	return deployments.ModuleConfig{
		PollInterval:       cfg.Spec.Deployments.PollInterval.Value,
		InitJobMaxDuration: cfg.Spec.Deployments.InitJobs.MaxDuration.Value,
		AgeIdentity:        cfg.Spec.GitOps.Secrets.Age.IdentityFile.Content,
		GlobalPruneEnabled: cfg.Spec.GitOps.Sync.Policy.Prune,
	}
}

func initializeUseCases(_ context.Context, cfg *config.Config, cnt *container) error {
	if cnt.Cluster.Storage != nil {
		cnt.StorageProfiles = usecase.NewStorage(cnt.Cluster.Storage, cnt.Swarm.Nodes, cnt.Swarm.Services)
	}
	if cnt.Cluster.ResourceProfiles != nil {
		cnt.ResourceProfiles = usecase.NewResourceProfiles(
			cnt.Cluster.ResourceProfiles, cnt.Resources.ServiceStore, cnt.Swarm.Services, cnt.Swarm.Nodes,
		)
	}
	proposals, err := selfheal.New(
		cnt.ConfigStore, cfg.Spec.GitOps.Sync.Policy.SelfHeal, cfg.Spec.GitOps.Git, cfg.Spec.DataDir,
	)
	if err != nil {
		return fmt.Errorf("initialize GitOps self-heal proposals: %w", err)
	}
	cnt.ServiceSelfHealChanger = usecase.NewServiceSelfHealChanger(cnt.Resources.ServiceStore, proposals)
	imageProposals, err := imagepin.New(cnt.ConfigStore, cfg.Spec.GitOps.Git, cfg.Spec.DataDir)
	if err != nil {
		return fmt.Errorf("initialize GitOps image pin proposals: %w", err)
	}
	cnt.ServiceImagePinner = usecase.NewServiceImagePinner(
		cnt.Resources.ServiceStore, cnt.Swarm.Services, imageProposals,
	)
	return nil
}

//nolint:funlen//not need
func main() {
	ctx := context.Background()

	slogx.RequestIDKey = "x-request-id"

	configPath := flag.String("config", "swarm-deploy.yaml", "Path to config file")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		slog.ErrorContext(ctx, "failed to load config", slog.Any("err", err))
		os.Exit(1)
	}

	logHandler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.Spec.System.Log.Level.Level()})
	slog.SetDefault(slog.New(slogx.NewChain(logHandler, loggingMiddlewares()...)))

	tracerProvider, err := sd.InitTracerProvider(ctx, cfg.Spec.System.Tracing, buildinfo.Info{
		Version: Version,
		Date:    BuildDate,
	})
	if err != nil {
		slog.ErrorContext(ctx, "failed to init tracing", slog.Any("err", err))
		os.Exit(1)
	}
	slog.SetDefault(slog.New(slogx.NewChain(logHandler, loggingMiddlewares()...)))

	assistantTexts, err := texts.New(string(cfg.Spec.System.Language.Effective()))
	if err != nil {
		slog.ErrorContext(ctx, "failed to initialize assistant texts", slog.Any("err", err))
		os.Exit(1)
	}

	err = os.MkdirAll(cfg.Spec.DataDir, 0o755)
	if err != nil {
		slog.ErrorContext(
			ctx,
			"failed to create data dir",
			slog.String("dir", cfg.Spec.DataDir),
			slog.Any("err", err),
		)
		os.Exit(1)
	}

	metricsGroup := metrics.NewGroup(metrics.CreateGroupParams{
		Namespace: "swarm_deploy",
		Assistant: cfg.Spec.Assistant.Enabled,
		MCP:       cfg.Spec.Assistant.Enabled,
	})
	if err = prometheus.Register(metricsGroup); err != nil {
		slog.ErrorContext(ctx, "failed to init metrics", slog.Any("err", err))
		os.Exit(1)
	}

	metricsGroup.BuildInfo.Set(Version, BuildDate)

	databases, err := storage.OpenSQLiteDatabases(
		ctx, cfg.Spec.DataDir, cfg.Spec.Database.Default.DSN, cfg.Spec.Database.Assistant.DSN,
		cfg.Spec.Assistant.Enabled,
	)
	if err != nil {
		slog.ErrorContext(ctx, "failed to open databases", slog.Any("err", err))
		os.Exit(1)
	}
	cnt := &container{
		Databases:      databases,
		FileSystem:     fs.TraceOS(),
		Metrics:        metricsGroup,
		AssistantTexts: assistantTexts,
	}

	dockerClient, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		slog.ErrorContext(ctx, "failed to init docker client", slog.Any("err", err))
		os.Exit(1)
	}

	cnt.Swarm = swarm.NewSwarm(dockerClient)
	cnt.DockerClient = dockerClient
	cnt.TaskLogs = logparser.NewService(cnt.Swarm.Services)

	for _, mod := range modules {
		slog.InfoContext(ctx, "[main] initializing module", slog.Any("module", mod.Name))

		err = mod.Initialize(ctx, cfg, cnt)
		if err != nil {
			slog.ErrorContext(ctx, "failed to init module", slog.Any("err", err),
				slog.String("module", mod.Name),
			)
			os.Exit(1)
		}

		slog.InfoContext(ctx, "[main] module initialized",
			slog.Any("module", mod.Name),
		)
	}

	webApplication, err := webserver.NewApplication(
		cfg.Spec.Web,
		cfg.Spec.System.Language,
		cnt.ConfigStore,
		cnt.GitOps,
		cnt.Deployments,
		cnt.Swarm,
		cnt.Event,
		cnt.Resources,
		cnt.Cluster,
		cnt.Cron,
		cnt.Recommendations.Store,
		cnt.AlertManagement.Store,
		cnt.Assistant,
		assistantTexts,
		cnt.TaskLogs,
		cnt.ResourceProfiles,
		cnt.StorageProfiles,
	)
	if err != nil {
		slog.ErrorContext(ctx, "failed to init web server", slog.Any("err", err))
		os.Exit(1)
	}

	healthServer := healthserver.NewApplication(cfg.Spec.HealthServer)
	syncControllerDone := make(chan struct{})

	entrypoints := []entrypoint.Entrypoint{
		serviceBootstrapEntrypoint(cnt.Resources.ServiceBootstrapper),
		initJobCleanupEntrypoint(cnt.Deployments.RunInitJobCleanup, syncControllerDone),
		{
			Name: "sync-controller",
			Run: func(ctx context.Context) error {
				defer close(syncControllerDone)

				return cnt.GitOps.Controller.Run(ctx)
			},
		},
		{
			Name: "event-dispatcher",
			Run: func(ctx context.Context) error {
				workerCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
				defer cancel()
				go func() { <-ctx.Done(); <-syncControllerDone; cancel() }()
				return cnt.Event.Run(workerCtx)
			},
		},
		webApplication.Entrypoint(),
		healthServer.Entrypoint(),
		{
			Name: "swarm-events",
			Run: func(ctx context.Context) error {
				return cnt.Swarm.Events.Run(ctx)
			},
		},
		{
			Name: "networks-collector",
			Run: func(ctx context.Context) error {
				return cnt.Resources.NetworkCollector.Run(ctx)
			},
		},
		{
			Name: "nodes-collector",
			Run: func(ctx context.Context) error {
				return cnt.Cluster.NodeCollector.Run(ctx)
			},
		},
		{
			Name: "secrets-collector",
			Run: func(ctx context.Context) error {
				return cnt.Resources.Secrets.Collector.Run(ctx)
			},
		},
	}

	if cfg.Spec.GitOps.Sync.Webhook.Enabled {
		webhookApplication, werr := webhookserver.NewApplication(
			cfg.Spec.GitOps.Sync.Webhook.Address, cfg, cnt.GitOps.Controller,
		)
		if werr != nil {
			slog.ErrorContext(ctx, "failed to create webhook application", slog.Any("err", werr))
			os.Exit(1)
		}

		entrypoints = append(entrypoints, webhookApplication.Entrypoint())
	}

	runner := entrypoint.NewRunner(entrypoints)

	slog.InfoContext(ctx, "starting swarm deploy",
		slog.String("web.address", cfg.Spec.Web.Address),
		slog.String("web.basePath", cfg.Spec.Web.BasePath),
		slog.String("web.security", cfg.Spec.Web.Security.Authentication.Strategy()),
		slog.String("webhook.address", cfg.Spec.GitOps.Sync.Webhook.Address),
		slog.Bool("webhook.enabled", cfg.Spec.GitOps.Sync.Webhook.Enabled),
		slog.String("healthServer.address", cfg.Spec.HealthServer.Address),
		slog.String("healthz.path", cfg.Spec.HealthServer.Healthz.Path),
		slog.String("metrics.path", cfg.Spec.HealthServer.Metrics.Path),
		slog.String("mode", cfg.Spec.GitOps.Sync.Mode),
		slog.String("repo", repositoryLogValue(cfg.Spec.GitOps.Git.Repository)),
		slog.String("log.level", cfg.Spec.System.Log.Level.String()),
		slog.Bool("assistant.enabled", cfg.Spec.Assistant.Enabled),
		slog.String("assistant.state", string(cnt.Assistant.State)),
	)
	err = runner.Run()
	err = closeClusterModule(ctx, cnt.Cluster, err)
	err = closeCronModule(ctx, cnt.Cron, err)
	if closeErr := databases.Close(); closeErr != nil {
		slog.ErrorContext(ctx, "failed to close databases", slog.Any("err", closeErr))
		if err == nil {
			err = closeErr
		}
	}
	if err != nil {
		slog.ErrorContext(ctx, "failed to run", slog.Any("err", err))
		shutdownTracing(tracerProvider)
		os.Exit(1)
	}

	shutdownTracing(tracerProvider)
}

func initJobCleanupEntrypoint(
	run func(context.Context, <-chan struct{}), syncControllerDone <-chan struct{},
) entrypoint.Entrypoint {
	return entrypoint.Entrypoint{
		Name: "init-job-cleanup",
		Run: func(ctx context.Context) error {
			// Final deployments can still enqueue deletions while GitOps shuts down.
			workerCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				run(workerCtx, syncControllerDone)
			}()
			select {
			case <-done:
				return nil
			case <-ctx.Done():
			}
			select {
			case <-done:
			case <-time.After(shutdownTimeout):
				cancel()
				<-done
				slog.WarnContext(ctx, "[initjob] cleanup shutdown timed out")
			}
			return nil
		},
	}
}

// serviceBootstrapEntrypoint runs once after consumers register, in the runner's lifecycle goroutine.
func serviceBootstrapEntrypoint(bootstrap *service.Bootstrapper) entrypoint.Entrypoint {
	return entrypoint.Entrypoint{
		Name: "service-bootstrap",
		Run: func(ctx context.Context) error {
			bootstrap.Run(ctx)
			return nil
		},
	}
}

func closeClusterModule(ctx context.Context, module *cluster.Module, runErr error) error {
	closeErr := module.Close()
	if closeErr == nil {
		return runErr
	}
	slog.ErrorContext(ctx, "failed to close cluster module", slog.Any("err", closeErr))
	if runErr != nil {
		return runErr
	}
	return closeErr
}

func closeCronModule(ctx context.Context, module *cron.Module, runErr error) error {
	if err := module.Close(); err != nil {
		slog.ErrorContext(ctx, "failed to close cron module", "err", err)
		if runErr == nil {
			return err
		}
	}
	return runErr
}

func loggingMiddlewares() []slogx.Middleware {
	middlewares := []slogx.Middleware{slogm.RequestID()}
	if tracing.Enabled() {
		middlewares = append(middlewares, tracing.LogTraceID())
	}

	return append(middlewares, logx.EventType(), security.LogUser())
}

func repositoryLogValue(repository string) string {
	return gitx.RepositoryIdentifier(repository)
}

func shutdownTracing(tracerProvider *sdktrace.TracerProvider) {
	if tracerProvider == nil {
		return
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := tracerProvider.Shutdown(shutdownCtx); err != nil {
		slog.ErrorContext(shutdownCtx, "failed to shutdown tracing", slog.Any("err", err))
	}
}

type module struct {
	Name       string
	Initialize func(ctx context.Context, cfg *config.Config, cnt *container) error
}

type container struct {
	// Databases owns the primary and optional dedicated Assistant connections.
	Databases *storage.SQLiteDatabases
	// DockerClient is the shared Docker API client.
	DockerClient *client.Client

	FileSystem      fs.FileSystem
	Metrics         *metrics.Group
	Swarm           *swarm.Swarm
	TaskLogs        *logparser.Service
	EventDispatcher dispatcher.Dispatcher
	ConfigStore     *configstore.ConfigStore

	Event *event.Module
	// Deployments owns deployment execution infrastructure.
	Deployments *deployments.Module
	// Aggregation provides shared read-only projections.
	Aggregation       *aggregation.Module
	ReleaseManagement *releasemanagement.Module
	Resources         *resources.Module
	// Cluster owns persisted node observations.
	Cluster *cluster.Module
	// Cron owns the optional Cron Controller connection.
	Cron            *cron.Module
	GitOps          *gitops.Module
	Recommendations *recommendations.Module
	AlertManagement *alertmanagement.Module
	Assistant       *assistant.Module
	AssistantTexts  *texts.Localizer
	// ServiceSelfHealChanger coordinates catalog and GitOps policy proposals.
	ServiceSelfHealChanger *usecase.ServiceSelfHealChanger
	// ServiceImagePinner coordinates runtime task evidence and GitOps image proposals.
	ServiceImagePinner *usecase.ServiceImagePinner
	// ResourceProfiles provides optional enriched Node Journal metrics.
	ResourceProfiles *usecase.ResourceProfiles
	// StorageProfiles provides optional storage observations and placement recommendations.
	StorageProfiles *usecase.Storage
}

// GetStorage returns the shared application database.
func (c *container) GetStorage() storage.Database { return c.Databases.Default }

// GetAssistantStorage returns the database for assistant-owned persistence.
func (c *container) GetAssistantStorage() (db storage.Database, dedicated bool, err error) {
	if c.Databases.AssistantError != nil {
		return nil, true, c.Databases.AssistantError
	}
	return c.Databases.Assistant, c.Databases.Assistant != c.Databases.Default, nil
}

// GetDockerClient returns the shared Docker API client.
func (c *container) GetDockerClient() *client.Client { return c.DockerClient }

func (c *container) GetFileSystem() fs.FileSystem {
	return c.FileSystem
}

func (c *container) GetMetrics() *metrics.Group {
	return c.Metrics
}

func (c *container) GetSwarm() *swarm.Swarm {
	return c.Swarm
}

// GetTaskLogs returns the shared task log parsing and filtering service.
func (c *container) GetTaskLogs() *logparser.Service {
	return c.TaskLogs
}

func (c *container) GetEventModule() *event.Module {
	return c.Event
}

// GetConfigStore returns the shared runtime configuration store.
func (c *container) GetConfigStore() *configstore.ConfigStore { return c.ConfigStore }

// GetClusterModule returns the initialized cluster module.
func (c *container) GetClusterModule() *cluster.Module {
	return c.Cluster
}

func (c *container) GetResourcesModule() *resources.Module {
	return c.Resources
}

// GetDeploymentsModule returns the initialized Deployments module.
func (c *container) GetDeploymentsModule() *deployments.Module {
	return c.Deployments
}

// GetReleaseManagementModule returns the Release Management read model.
func (c *container) GetReleaseManagementModule() *releasemanagement.Module {
	return c.ReleaseManagement
}

func (c *container) GetGitOpsModule() *gitops.Module {
	return c.GitOps
}

func (c *container) GetRecommendationsModule() *recommendations.Module {
	return c.Recommendations
}

// GetAlertManagementModule returns the initialized Alert Management module.
func (c *container) GetAlertManagementModule() *alertmanagement.Module {
	return c.AlertManagement
}

// GetAggregationModule returns initialized shared read projections.
func (c *container) GetAggregationModule() *aggregation.Module { return c.Aggregation }
