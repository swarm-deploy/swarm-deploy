package webserver

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/artarts36/go-entrypoint"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/authenticator"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/handlers"
	assistanthttp "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/handlers/assistant"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/httpresponse"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/middlewares"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/pwa"
	alertdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops"
	recommendationstore "github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/logparser"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/tracing"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	"github.com/swarm-deploy/swarm-deploy/ui"
)

const (
	readHeaderTimeout      = 10 * time.Second
	apiRequestBodyMaxBytes = 1 << 20 // 1 MiB
)

type Application struct {
	server *http.Server
}

const indexHtml = "index.html"

type uiRuntimeConfig struct {
	// BasePath is the browser-visible root of the application.
	BasePath string `json:"basePath"`
	// Locale selects the UI language.
	Locale string `json:"locale"`
	// CanExplainDeployment controls the assistant action for a failed attempt.
	CanExplainDeployment bool `json:"canExplainDeployment"`
}

func buildSPAFallbackHandler(uiFS fs.FS, runtime uiRuntimeConfig, pwaConfig config.WebPWASpec) http.Handler {
	fileServer := http.FileServer(http.FS(uiFS))
	indexBytes, indexErr := fs.ReadFile(uiFS, indexHtml)
	if indexErr != nil {
		panic(fmt.Errorf("read embedded index.html: %w", indexErr))
	}
	indexBytes = injectRuntimeConfig(indexBytes, runtime)
	manifestBytes, manifestErr := pwa.Prepare(uiFS, runtime.Locale, pwaConfig)
	if manifestErr != nil {
		panic(manifestErr)
	}

	serveIndex := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(indexBytes))
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}

		cleanPath := path.Clean(strings.TrimPrefix(r.URL.Path, "/"))
		if cleanPath == "." || cleanPath == "/" || cleanPath == "" {
			cleanPath = indexHtml
		}

		if cleanPath == indexHtml {
			serveIndex(w, r)
			return
		}
		if cleanPath == pwa.ManifestFile && manifestBytes != nil {
			w.Header().Set("Content-Type", "application/manifest+json")
			http.ServeContent(w, r, pwa.ManifestFile, time.Time{}, bytes.NewReader(manifestBytes))
			return
		}

		file, err := uiFS.Open(cleanPath)
		if err != nil {
			serveIndex(w, r)
			return
		}
		defer file.Close()

		info, err := file.Stat()
		if err != nil || info.IsDir() {
			serveIndex(w, r)
			return
		}

		fileServer.ServeHTTP(w, r)
	})
}

func injectRuntimeConfig(indexBytes []byte, runtime uiRuntimeConfig) []byte {
	baseHref := runtime.BasePath
	if baseHref != "/" {
		baseHref += "/"
	}

	runtimeConfig, err := json.Marshal(runtime, jsontext.EscapeForHTML(true), jsontext.EscapeForJS(true))
	if err != nil {
		panic(fmt.Errorf("encode UI runtime config: %w", err))
	}

	injection := fmt.Sprintf(
		`<base href="%s"><script id="swarm-deploy-runtime-config" type="application/json">%s</script>`,
		html.EscapeString(baseHref),
		runtimeConfig,
	)

	indexBytes = bytes.Replace(indexBytes, []byte(`<html lang="en">`), []byte(`<html lang="`+runtime.Locale+`">`), 1)
	return bytes.Replace(indexBytes, []byte("<head>"), []byte("<head>"+injection), 1)
}

// Keep the guard inside authentication and base-path routing, including raw Markdown exports.
func withUnavailableAssistant(next *generated.Server, localizer *texts.Localizer) http.Handler {
	failure := httpresponse.WithCode(http.StatusServiceUnavailable, "assistant_storage_unavailable",
		localizer.Text("http.storage_unavailable"), nil)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route, ok := next.FindPath(r.Method, r.URL)
		if !ok || route.OperationGroup() != "Assistant" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		httpresponse.WriteError(w, failure)
	})
}

func buildRouter(
	runtime uiRuntimeConfig,
	pwaConfig config.WebPWASpec,
	apiHandler http.Handler,
	uiFS fs.FS,
) http.Handler {
	mux := http.NewServeMux()

	mountedAPIHandler := apiHandler
	mountedUIHandler := buildSPAFallbackHandler(uiFS, runtime, pwaConfig)
	basePath := runtime.BasePath
	if basePath != "/" {
		mountedAPIHandler = http.StripPrefix(basePath, mountedAPIHandler)
		mountedUIHandler = http.StripPrefix(basePath, mountedUIHandler)
	}

	mux.Handle(joinBasePath(basePath, "/api/"), mountedAPIHandler)
	router := weblinks.NewRouter("", basePath)
	overview := router.Overview()
	mux.HandleFunc(joinBasePath(basePath, "/ui"), func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, overview, http.StatusMovedPermanently)
	})
	mux.HandleFunc(joinBasePath(basePath, "/ui/"), func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, overview, http.StatusMovedPermanently)
	})
	mux.Handle(basePathWithTrailingSlash(basePath), mountedUIHandler)

	return mux
}

func joinBasePath(basePath, route string) string {
	if basePath == "/" {
		return route
	}

	return basePath + route
}

func basePathWithTrailingSlash(basePath string) string {
	if basePath == "/" {
		return basePath
	}

	return basePath + "/"
}

func routeFinderWithBasePath(basePath string, findRoute middlewares.RouteFinder) middlewares.RouteFinder {
	if basePath == "/" {
		return findRoute
	}

	return func(method, requestPath string) (generated.Route, bool) {
		if requestPath != basePath && !strings.HasPrefix(requestPath, basePath+"/") {
			return generated.Route{}, false
		}

		requestPath = strings.TrimPrefix(requestPath, basePath)
		if requestPath == "" {
			requestPath = "/"
		}

		return findRoute(method, requestPath)
	}
}

func NewApplication(
	webConfig config.WebSpec,
	language config.Language,
	stackProvider config.StackProvider,
	gitopsModule *gitops.Module,
	deploymentsModule *deployments.Module,
	swarmService *swarm.Swarm,
	eventModule *event.Module,
	resourcesModule *resources.Module,
	clusterModule *cluster.Module,
	cronModule *cron.Module,
	recommendations recommendationstore.Store,
	alerts alertdomain.Store,
	assistantModule *assistant.Module,
	assistantTexts *texts.Localizer,
	taskLogs *logparser.Service,
	profiles *usecase.ResourceProfiles,
	storageProfiles *usecase.Storage,
) (*Application, error) {
	assistantHandler := assistanthttp.New(
		assistantModule.Service,
		assistantTexts,
		weblinks.NewRouter(webConfig.Origin, webConfig.BasePath),
		deploymentsModule.Store,
		alerts,
	)
	h := handlers.New(
		webConfig,
		cronModule.Client, cronModule.Enabled,
		stackProvider,
		gitopsModule.Store,
		gitopsModule.SyncPauses,
		gitopsModule.Controller,
		gitopsModule.GitRepository,
		swarmService,
		eventModule.History,
		resourcesModule.ServiceStore,
		clusterModule.NodeStore,
		clusterModule.Journal,
		resourcesModule.NetworkStore,
		resourcesModule.Secrets.Store,
		resourcesModule.SecretManagers,
		recommendations,
		alerts,
		assistantHandler,
		deploymentsModule.Store,
		taskLogs,
		eventModule.Dispatcher,
		profiles,
		storageProfiles,
	)

	apiHandler, err := generated.NewServer(h, h,
		generated.WithNotFound(handlers.HandleNotFound),
		generated.WithMethodNotAllowed(handlers.HandleMethodNotAllowed),
		generated.WithErrorHandler(assistanthttp.LocalizedHTTPErrorHandler(assistantTexts, handlers.HandleHTTPError)))
	if err != nil {
		return nil, fmt.Errorf("build ogen api server: %w", err)
	}

	var api http.Handler = apiHandler
	if assistantModule.State == assistant.StateUnavailable {
		api = withUnavailableAssistant(apiHandler, assistantTexts)
	}
	api = http.MaxBytesHandler(api, apiRequestBodyMaxBytes)
	handler := buildRouter(uiRuntimeConfig{
		BasePath: webConfig.BasePath, Locale: string(language),
		CanExplainDeployment: assistantModule.CanExplainDeployment,
	}, webConfig.PWA, api, ui.FS)
	auth, err := authenticator.Create(webConfig.Security.Authentication)
	if err != nil {
		return nil, fmt.Errorf("build authenticator: %w", err)
	}

	handler = middlewares.Authorize(handler, auth, eventModule.Dispatcher, webConfig.BasePath)
	handler = middlewares.NewLog(
		handler,
		routeFinderWithBasePath(webConfig.BasePath, apiHandler.FindRoute),
	)

	if tracing.Enabled() {
		handler = middlewares.Trace(handler)
	}

	handler = middlewares.Recovery(handler, webConfig.BasePath)

	return &Application{
		server: &http.Server{
			Addr:              webConfig.Address,
			Handler:           handler,
			ReadHeaderTimeout: readHeaderTimeout,
		},
	}, nil
}

func (a *Application) Entrypoint() entrypoint.Entrypoint {
	return entrypoint.HTTPServer("web-server", a.server)
}
