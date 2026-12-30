package webserver

import (
	"bytes"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/pwa"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster"
	clusterrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops"
	gitx "github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	resourcesecrets "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets"
	secretstore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/secrets/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/logparser"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"github.com/swarm-deploy/swarm-deploy/ui"
	"go.uber.org/mock/gomock"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/net/html"
)

func newTestApplication(t *testing.T, webConfig config.WebSpec, language config.Language) *Application {
	t.Helper()
	return newTestApplicationWithAssistant(t, webConfig, language, assistant.StateDisabled)
}

func newTestApplicationWithAssistant(
	t *testing.T, webConfig config.WebSpec, language config.Language, state assistant.State,
) *Application {
	t.Helper()
	ctrl := gomock.NewController(t)
	gitRepository := gitx.NewMockRepository(ctrl)
	db := testutil.OpenSQLite(t)
	secretsStore := secretstore.NewSQLStore(db)
	serviceManager := swarm.NewMockServiceManager(ctrl)

	localizer, err := texts.New(string(language))
	require.NoError(t, err)
	mod := &assistant.Module{State: state}
	if state == assistant.StateDisabled {
		mod.Service = assistant.NewDisabledAssistant(localizer)
	}
	app, err := NewApplication(
		webConfig,
		language,
		nil,
		&gitops.Module{GitRepository: gitRepository},
		&deployments.Module{},
		&swarm.Swarm{Services: serviceManager},
		&event.Module{},
		&resources.Module{Secrets: &resourcesecrets.Domain{Store: secretsStore}},
		&cluster.Module{NodeStore: clusterrepository.NewNodeRepository(db)},
		&cron.Module{},
		nil,
		nil,
		mod,
		localizer,
		logparser.NewService(serviceManager),
		nil,
		nil,
	)
	require.NoError(t, err, "new application")
	return app
}

func TestBasePathAndSPAFallbackMiddleware(t *testing.T) {
	testCases := []struct {
		name               string
		method             string
		basePath           string
		requestPath        string
		wantCode           int
		wantLocation       string
		wantBody           string
		wantAPIRequestPath string
	}{
		{name: "root", basePath: "/", requestPath: "/", wantCode: http.StatusOK, wantBody: "<html"},
		{name: "overview fallback", basePath: "/", requestPath: "/overview", wantCode: http.StatusOK, wantBody: "<html"},
		{name: "secrets fallback", basePath: "/", requestPath: "/secrets", wantCode: http.StatusOK, wantBody: "<html"},
		{name: "reject non-read fallback", method: http.MethodPost, basePath: "/", requestPath: "/overview", wantCode: http.StatusNotFound},
		{name: "legacy UI root", basePath: "/", requestPath: "/ui", wantCode: http.StatusMovedPermanently, wantLocation: "/overview"},
		{name: "legacy UI prefix", basePath: "/", requestPath: "/ui/legacy", wantCode: http.StatusMovedPermanently, wantLocation: "/overview"},
		{
			name:        "root deep link",
			basePath:    "/",
			requestPath: "/services/app/api",
			wantCode:    http.StatusOK,
			wantBody:    `"basePath":"/"`,
		},
		{
			name:        "nested deep link",
			basePath:    "/infrastructure/swarm",
			requestPath: "/infrastructure/swarm/services/app/api",
			wantCode:    http.StatusOK,
			wantBody:    `<base href="/infrastructure/swarm/">`,
		},
		{
			name:        "nested static asset",
			basePath:    "/infrastructure/swarm",
			requestPath: "/infrastructure/swarm/assets/app.js",
			wantCode:    http.StatusOK,
			wantBody:    "console.log('app')",
		},
		{
			name:               "nested API",
			basePath:           "/infrastructure/swarm",
			requestPath:        "/infrastructure/swarm/api/v1/stacks",
			wantCode:           http.StatusTeapot,
			wantAPIRequestPath: "/api/v1/stacks",
		},
		{
			name:               "nested SSE",
			basePath:           "/infrastructure/swarm",
			requestPath:        "/infrastructure/swarm/api/tasks/task-1/logs",
			wantCode:           http.StatusTeapot,
			wantAPIRequestPath: "/api/tasks/task-1/logs",
		},
		{
			name:         "nested UI redirect",
			basePath:     "/infrastructure/swarm",
			requestPath:  "/infrastructure/swarm/ui/legacy",
			wantCode:     http.StatusMovedPermanently,
			wantLocation: "/infrastructure/swarm/overview",
		},
		{
			name:        "API outside nested base path is not SPA fallback",
			basePath:    "/infrastructure/swarm",
			requestPath: "/api/v1/stacks",
			wantCode:    http.StatusNotFound,
			wantBody:    "404 page not found",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			var apiRequestPath string
			apiHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				apiRequestPath = r.URL.Path
				w.WriteHeader(http.StatusTeapot)
			})
			uiFS := fstest.MapFS{
				"index.html":    &fstest.MapFile{Data: []byte("<html><head></head><body>app</body></html>")},
				"assets/app.js": &fstest.MapFile{Data: []byte("console.log('app')")},
			}
			handler := buildRouter(uiRuntimeConfig{BasePath: testCase.basePath, Locale: "en"}, config.WebPWASpec{}, apiHandler, uiFS)

			rec := httptest.NewRecorder()
			req := httptest.NewRequest(testCase.method, testCase.requestPath, nil)
			handler.ServeHTTP(rec, req)

			assert.Equal(t, testCase.wantCode, rec.Code, "status mismatch")
			assert.Equal(t, testCase.wantLocation, rec.Header().Get("Location"), "redirect mismatch")
			if testCase.wantBody != "" {
				assert.Contains(t, rec.Body.String(), testCase.wantBody, "body mismatch")
			}
			assert.Equal(t, testCase.wantAPIRequestPath, apiRequestPath, "API path mismatch")
		})
	}
}

func TestDeploymentExplanationCapability(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		runtime := uiRuntimeConfig{BasePath: "/", Locale: "en", CanExplainDeployment: enabled}
		index, err := fs.ReadFile(ui.FS, indexHtml)
		require.NoError(t, err)
		assert.Contains(t, string(injectRuntimeConfig(index, runtime)), `"canExplainDeployment":`+strconv.FormatBool(enabled))
	}
}

func TestEmbeddedUIWithBasePath(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		basePath string
		prefix   string
		language config.Language
		locale   string
	}{
		{name: "root", basePath: "/", prefix: "", language: config.LanguageEnglish, locale: "en"},
		{name: "nested", basePath: "/infrastructure/swarm", prefix: "/infrastructure/swarm", language: config.LanguageRussian, locale: "ru"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			index, err := fs.ReadFile(ui.FS, indexHtml)
			require.NoError(t, err)
			page := string(injectRuntimeConfig(index, uiRuntimeConfig{BasePath: testCase.basePath, Locale: string(testCase.language)}))
			assert.Contains(t, page, `<base href="`+testCase.prefix+`/">`)
			assert.Contains(t, page, `"basePath":"`+testCase.basePath+`"`)
			assert.Contains(t, page, `"locale":"`+testCase.locale+`"`)
			assert.Contains(t, page, `<html lang="`+testCase.locale+`">`)
		})
	}
}

func TestPWAURLsFromServicePage(t *testing.T) {
	shortcutIconPaths := []string{"icons/shortcut-assistant.png", "icons/shortcut-events.png"}
	uiFS := ui.FS
	if _, err := fs.Stat(uiFS, "assets"); errors.Is(err, fs.ErrNotExist) {
		// A clean checkout embeds a placeholder index. Mirror Vite's production base for Go-only runs.
		index, err := os.ReadFile("../../../ui/index.html")
		require.NoError(t, err)
		manifest, err := os.ReadFile("../../../ui/public/manifest.webmanifest")
		require.NoError(t, err)
		files := fstest.MapFS{
			"index.html":           {Data: []byte(strings.ReplaceAll(string(index), "%BASE_URL%", "./"))},
			"manifest.webmanifest": {Data: manifest},
		}
		for _, iconPath := range shortcutIconPaths {
			data, err := os.ReadFile("../../../ui/public/" + iconPath)
			require.NoError(t, err)
			files[iconPath] = &fstest.MapFile{Data: data}
		}
		uiFS = files
	}

	for _, tc := range []struct {
		name              string
		basePath          string
		prefix            string
		locale            string
		pwa               config.WebPWASpec
		wantName          string
		wantShortName     string
		wantShortcutNames [2]string
	}{
		{
			name:              "root with default name",
			basePath:          "/",
			locale:            "en",
			wantName:          "Swarm Deploy",
			wantShortName:     "Swarm Deploy",
			wantShortcutNames: [2]string{"Ask the assistant", "Events & Alerts"},
		},
		{
			name:              "prefix with custom name",
			basePath:          "/infra/swarm",
			prefix:            "/infra/swarm",
			locale:            "ru",
			pwa:               config.WebPWASpec{Name: "My Cluster", ShortName: "mc"},
			wantName:          "My Cluster",
			wantShortName:     "mc",
			wantShortcutNames: [2]string{"Спросить ассистента", "События и алерты"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const origin = "https://swarm.example"
			page, err := url.Parse(origin + tc.prefix + "/services/app/api")
			require.NoError(t, err)
			index, err := fs.ReadFile(uiFS, indexHtml)
			require.NoError(t, err)
			runtime := uiRuntimeConfig{BasePath: tc.basePath, Locale: tc.locale}
			doc, err := html.Parse(bytes.NewReader(injectRuntimeConfig(index, runtime)))
			require.NoError(t, err)
			head := findPWAElement(t, doc, "head", "")
			base := resolvePWAURL(t, page, pwaAttr(findPWAElement(t, head, "base", ""), "href"))
			manifestLink := findPWAElement(t, head, "link", "manifest")
			manifestURL := resolvePWAURL(t, base, pwaAttr(manifestLink, "href"))
			appleLink := findPWAElement(t, head, "link", "apple-touch-icon")
			appleURL := resolvePWAURL(t, base, pwaAttr(appleLink, "href"))
			assert.Equal(t, "use-credentials", pwaAttr(manifestLink, "crossorigin"))
			assert.Equal(t, origin+tc.prefix+"/manifest.webmanifest", manifestURL.String())
			assert.Equal(t, origin+tc.prefix+"/icons/apple-touch-icon.png", appleURL.String())

			data, err := pwa.Prepare(uiFS, tc.locale, tc.pwa)
			require.NoError(t, err)
			var manifest struct {
				Name      string `json:"name"`
				ShortName string `json:"short_name"`
				StartURL  string `json:"start_url"`
				Scope     string `json:"scope"`
				Icons     []struct {
					Src string `json:"src"`
				} `json:"icons"`
				Shortcuts []struct {
					Name  string `json:"name"`
					URL   string `json:"url"`
					Icons []struct {
						Src     string `json:"src"`
						Sizes   string `json:"sizes"`
						Type    string `json:"type"`
						Purpose string `json:"purpose"`
					} `json:"icons"`
				} `json:"shortcuts"`
			}
			require.NoError(t, json.Unmarshal(data, &manifest))
			assert.Equal(t, tc.wantName, manifest.Name)
			assert.Equal(t, tc.wantShortName, manifest.ShortName)
			assert.Equal(t, origin+tc.prefix+"/", resolvePWAURL(t, manifestURL, manifest.StartURL).String())
			assert.Equal(t, origin+tc.prefix+"/", resolvePWAURL(t, manifestURL, manifest.Scope).String())

			require.Len(t, manifest.Shortcuts, 2)
			assert.Equal(t, tc.wantShortcutNames[0], manifest.Shortcuts[0].Name)
			assert.Equal(t, tc.wantShortcutNames[1], manifest.Shortcuts[1].Name)
			assert.Equal(t, origin+tc.prefix+"/overview?assistant=new", resolvePWAURL(t, manifestURL, manifest.Shortcuts[0].URL).String())
			assert.Equal(t, origin+tc.prefix+"/events", resolvePWAURL(t, manifestURL, manifest.Shortcuts[1].URL).String())

			for i, shortcut := range manifest.Shortcuts {
				require.Len(t, shortcut.Icons, 1)
				icon := shortcut.Icons[0]
				assert.Equal(t, "192x192", icon.Sizes)
				assert.Equal(t, "image/png", icon.Type)
				assert.Equal(t, "any", icon.Purpose)
				encoded, ok := strings.CutPrefix(icon.Src, "data:image/png;base64,")
				require.True(t, ok, "shortcut icon must be embedded as a PNG data URL")
				data, err := base64.StdEncoding.DecodeString(encoded)
				require.NoError(t, err)
				want, err := fs.ReadFile(uiFS, shortcutIconPaths[i])
				require.NoError(t, err)
				assert.Equal(t, want, data)
				iconImage, err := png.Decode(bytes.NewReader(data))
				require.NoError(t, err)
				assert.Equal(t, 192, iconImage.Bounds().Dx())
				assert.Equal(t, 192, iconImage.Bounds().Dy())
				assert.True(t, hasVisiblePixel(iconImage), "%s is fully transparent", shortcutIconPaths[i])
			}

			var icons []string
			for _, icon := range manifest.Icons {
				icons = append(icons, resolvePWAURL(t, manifestURL, icon.Src).String())
			}
			assert.ElementsMatch(t, []string{
				origin + tc.prefix + "/icons/icon-192.png",
				origin + tc.prefix + "/icons/icon-512.png",
				origin + tc.prefix + "/icons/icon-maskable-512.png",
			}, icons)
		})
	}
}

func hasVisiblePixel(img image.Image) bool {
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if _, _, _, alpha := img.At(x, y).RGBA(); alpha != 0 {
				return true
			}
		}
	}
	return false
}

func findPWAElement(t *testing.T, parent *html.Node, tag, rel string) *html.Node {
	t.Helper()
	for node := range parent.Descendants() {
		if node.Type == html.ElementNode && node.Data == tag && (rel == "" || pwaAttr(node, "rel") == rel) {
			return node
		}
	}
	require.FailNowf(t, "missing HTML element", "tag=%q rel=%q", tag, rel)
	return nil
}

func pwaAttr(node *html.Node, key string) string {
	for _, attr := range node.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func resolvePWAURL(t *testing.T, base *url.URL, ref string) *url.URL {
	t.Helper()
	require.NotEmpty(t, ref)
	resolved, err := base.Parse(ref)
	require.NoError(t, err)
	return resolved
}

func TestUnavailableAssistantRoutes(t *testing.T) {
	app := newTestApplicationWithAssistant(t, config.WebSpec{Address: ":0", BasePath: "/swarm"},
		config.LanguageRussian, assistant.StateUnavailable)
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/assistant/suggestions"},
		{http.MethodPost, "/api/v1/assistant/chat"},
		{http.MethodGet, "/api/v1/assistant/chats"},
		{http.MethodGet, "/api/v1/assistant/chats/id"},
		{http.MethodGet, "/api/v1/assistant/chats/id%2Fescaped"},
		{http.MethodGet, "/api/v1/assistant/chats/id/export.md"},
		{http.MethodPut, "/api/v1/assistant/chats/id/title"},
		{http.MethodPut, "/api/v1/assistant/chats/id/read"},
		{http.MethodPost, "/api/v1/assistant/chats/id/postmortem"},
		{http.MethodGet, "/api/v1/assistant/artifacts"},
		{http.MethodGet, "/api/v1/assistant/postmortems"},
		{http.MethodGet, "/api/v1/assistant/postmortems/id"},
		{http.MethodGet, "/api/v1/assistant/usage"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			app.server.Handler.ServeHTTP(rec, httptest.NewRequest(tc.method, "/swarm"+tc.path, nil))
			require.Equal(t, http.StatusServiceUnavailable, rec.Code)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			assert.JSONEq(t, `{"error_code":"assistant_storage_unavailable",
				"error_message":"Хранилище ассистента недоступно. Восстановите доступ к базе данных и перезапустите swarm-deploy."}`, rec.Body.String())
		})
	}
	for _, tc := range []struct {
		method string
		path   string
		status int
	}{
		{http.MethodGet, "/api/v1/config", http.StatusOK},
		{http.MethodGet, "/api/v1/assistant/unknown", http.StatusNotFound},
		{http.MethodDelete, "/api/v1/assistant/chats", http.StatusMethodNotAllowed},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			app.server.Handler.ServeHTTP(rec, httptest.NewRequest(tc.method, "/swarm"+tc.path, nil))
			assert.Equal(t, tc.status, rec.Code)
			assert.NotContains(t, rec.Body.String(), "assistant_storage_unavailable")
		})
	}
}

func TestDisabledAssistantIsNotAnOutage(t *testing.T) {
	app := newTestApplication(t, config.WebSpec{Address: ":0", BasePath: "/"}, config.LanguageEnglish)
	rec := httptest.NewRecorder()
	app.server.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/chats", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestUnavailableAssistantRequiresAuthentication(t *testing.T) {
	web := config.WebSpec{Address: ":0", BasePath: "/"}
	web.Security.Authentication.AuthProxy.LoginHeader = "X-Remote-User"
	app := newTestApplicationWithAssistant(t, web, config.LanguageEnglish, assistant.StateUnavailable)
	rec := httptest.NewRecorder()
	app.server.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/chats", nil))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.NotContains(t, rec.Body.String(), "assistant_storage_unavailable")
}

func TestAPITransportErrors(t *testing.T) {
	app := newTestApplication(t, config.WebSpec{Address: ":0", BasePath: "/swarm"}, config.LanguageEnglish)
	const path = "/swarm/api/v1/config"
	const chat = "/swarm/api/v1/assistant/chat"
	for _, tc := range []struct {
		name, method, url, contentType, body string
		status                               int
		code                                 string
	}{
		{"unknown path", "GET", "/swarm/api/private-value", "", "", 404, "not_found"},
		{"wrong method", "DELETE", path, "", "", 405, "method_not_allowed"},
		{"options", "OPTIONS", path, "", "", 204, ""},
		{"malformed event ID", "GET", "/swarm/api/v1/events/not-a-uuid", "", "", 400, "invalid_argument"},
		{"empty stack", "GET", "/swarm/api/v1/services?stack=", "", "", 400, "invalid_argument"},
		{"deployment interval", "GET", "/swarm/api/v1/stacks/app/deployments/activity?interval=monthly", "", "", 400, "invalid_argument"},
		{"usage period missing", "GET", "/swarm/api/v1/assistant/usage", "", "", 400, "invalid_argument"},
		{"invalid usage date", "GET", "/swarm/api/v1/assistant/usage?from=2026-02-30&to=2026-03-07&interval=weekly", "", "", 400, "invalid_argument"},
		{"usage interval", "GET", "/swarm/api/v1/assistant/usage?from=2026-02-01&to=2026-03-07&interval=yearly", "", "", 400, "invalid_argument"},
		{"volume status", "GET", "/swarm/api/v1/swarm/storage/volumes?status=bad", "", "", 400, "invalid_argument"},
		{"volume limit", "GET", "/swarm/api/v1/swarm/storage/volumes?limit=0", "", "", 400, "invalid_argument"},
		{"volume lookback", "GET", "/swarm/api/v1/swarm/nodes/a/storage/volumes/data?lookback_days=91", "", "", 400, "invalid_argument"},
		{"profile window", "GET", "/swarm/api/v1/swarm/services/api/resource-profile?window=2h", "", "", 400, "invalid_argument"},
		{"consumer sort", "GET", "/swarm/api/v1/nodes/node-1/top-consumers?sortBy=bad", "", "", 400, "invalid_argument"},
		{"consumer limit", "GET", "/swarm/api/v1/nodes/node-1/top-consumers?limit=0", "", "", 400, "invalid_argument"},
		{"missing sequence", "PUT", "/swarm/api/v1/assistant/chats/chat/read", "application/json", `{}`, 400, "invalid_argument"},
		{"negative sequence", "PUT", "/swarm/api/v1/assistant/chats/chat/read", "application/json", `{"sequence":-1}`, 400, "invalid_argument"},
		{"missing title", "PUT", "/swarm/api/v1/assistant/chats/chat/title", "application/json", `{}`, 400, "invalid_argument"},
		{"missing turn", "POST", "/swarm/api/v1/assistant/chats/c/cancel", "application/json", `{}`, 400, "invalid_argument"},
		{"missing label value", "PUT", "/swarm/api/v1/nodes/node-1/labels/region", "application/json", `{}`, 400, "invalid_argument"},
		{"replicas fraction", "PUT", "/swarm/api/v1/swarm/services/service-id/replicas", "application/json", `{"replicas":1.5}`, 400, "invalid_argument"},
		{"replicas string", "PUT", "/swarm/api/v1/swarm/services/service-id/replicas", "application/json", `{"replicas":"2"}`, 400, "invalid_argument"},
		{"replicas null", "PUT", "/swarm/api/v1/swarm/services/service-id/replicas", "application/json", `{"replicas":null}`, 400, "invalid_argument"},
		{"replicas missing", "PUT", "/swarm/api/v1/swarm/services/service-id/replicas", "application/json", `{}`, 400, "invalid_argument"},
		{"replicas overflow", "PUT", "/swarm/api/v1/swarm/services/service-id/replicas", "application/json", `{"replicas":9223372036854775808}`, 400, "invalid_argument"},
		{"replicas invalid json", "PUT", "/swarm/api/v1/swarm/services/service-id/replicas", "application/json", `{`, 400, "invalid_argument"},
		{"malformed JSON", "POST", chat, "application/json", `{"message":private-value}`, 400, "invalid_argument"},
		{"unsupported media", "POST", chat, "text/plain", "private-value", 415, "unsupported_media_type"},
		{"too large", "POST", chat, "application/json", `{"message":"` + strings.Repeat("x", apiRequestBodyMaxBytes) + `"}`, 413, "request_too_large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.url, strings.NewReader(tc.body))
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}
			app.server.Handler.ServeHTTP(rec, req)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			if tc.status == http.StatusNoContent {
				assert.Empty(t, rec.Body.String())
				return
			}
			if tc.status == http.StatusMethodNotAllowed {
				assert.Contains(t, rec.Header().Get("Allow"), "GET")
			}
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			var body generated.ErrorResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			assert.Equal(t, tc.code, body.ErrorCode)
			assert.NotEmpty(t, body.ErrorMessage)
			assert.NotContains(t, rec.Body.String(), "private-value")
			assert.NotContains(t, rec.Body.String(), "SELECT")
		})
	}
}

func TestBasicChallengeUnderBasePath(t *testing.T) {
	web := config.WebSpec{Address: ":0", BasePath: "/swarm"}
	hash, err := bcrypt.GenerateFromPassword([]byte("test"), bcrypt.MinCost)
	require.NoError(t, err)
	web.Security.Authentication.Basic.HTPasswdFile.Path = "test.htpasswd"
	web.Security.Authentication.Basic.HTPasswdFile.Content = append([]byte("user:"), hash...)
	app := newTestApplication(t, web, config.LanguageEnglish)
	for _, path := range []string{"/swarm/api/v1/config", "/swarm/ui/"} {
		rec := httptest.NewRecorder()
		app.server.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Equal(t, `Basic realm="swarm-deploy", charset="UTF-8"`, rec.Header().Get("WWW-Authenticate"))
		if path == "/swarm/ui/" {
			assert.Equal(t, "Unauthorized\n", rec.Body.String())
		} else {
			assert.JSONEq(t, `{"error_code":"unauthorized","error_message":"Unauthorized"}`, rec.Body.String())
		}
	}
}
