package middlewares

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
)

func TestProtectCronPosts(t *testing.T) {
	const (
		requestURL = "http://swarm.example/deploy/api/v1/cron/jobs/job/runs"
		origin     = "https://swarm.example"
		jsonType   = "application/json"
	)
	for _, strategy := range []string{
		config.AuthenticationStrategyNone, config.AuthenticationStrategyBasic, config.AuthenticationStrategyAuthProxy,
	} {
		t.Run(strategy, func(t *testing.T) {
			for _, tt := range []struct {
				name, requestOrigin, publicOrigin, fetchSite, forwardedProto, action, mediaType string
				want                                                                            int
				code                                                                            string
			}{
				{"CLI", "", "", "", "", "cron", jsonType, 204, ""},
				{"reverse proxy without public origin", origin, "", "", "", "cron", jsonType, 204, ""},
				{"reverse proxy with public origin", origin, origin, "", "", "cron", jsonType, 204, ""},
				{"public origin with different upstream Host", "https://other.example", "https://other.example",
					"same-origin", "", "cron", jsonType, 204, ""},
				{"content-type parameters", origin, origin, "same-origin", "", "cron", jsonType + "; charset=utf-8", 204, ""},
				{"public origin scheme mismatch", "http://swarm.example", origin, "same-origin", "", "cron", jsonType,
					403, "forbidden"},
				{"public origin host mismatch", origin + ":8080", origin, "same-origin", "", "cron", jsonType,
					403, "forbidden"},
				{"other origin with forged fetch site", "https://other.example", "", "same-origin", "", "cron", jsonType,
					403, "forbidden"},
				{"null origin", "null", "", "same-origin", "", "cron", jsonType, 403, "forbidden"},
				{"null origin with public origin", "null", origin, "same-origin", "", "cron", jsonType, 403, "forbidden"},
				{"cross-site fetch", origin, origin, "cross-site", "", "cron", jsonType, 403, "forbidden"},
				{"same-site cross-origin fetch", "", "", "same-site", "", "cron", jsonType, 403, "forbidden"},
				{"missing action", "", "", "", "", "", jsonType, 403, "forbidden"},
				{"wrong action", "", "", "", "", "CRON", jsonType, 403, "forbidden"},
				{"missing content type", "", "", "", "", "cron", "", 415, "unsupported_media_type"},
				{"wrong content type", origin, "", "", "", "cron", "text/plain", 415, "unsupported_media_type"},
				{"invalid content type", origin, "", "", "", "cron", "application/json; charset", 415, "unsupported_media_type"},
				{"matching forwarded scheme", origin, "", "", "https", "cron", jsonType, 204, ""},
				{"mismatched forwarded scheme", origin, "", "", "http", "cron", jsonType, 204, ""},
				{"configured origin takes precedence", origin, origin, "", "http", "cron", jsonType, 204, ""},
			} {
				t.Run(tt.name, func(t *testing.T) {
					var publicOrigin *url.URL
					if tt.publicOrigin != "" {
						var err error
						publicOrigin, err = url.Parse(tt.publicOrigin)
						require.NoError(t, err)
					}
					called := false
					handler := ProtectCronPosts(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						called = true
						w.WriteHeader(http.StatusNoContent)
					}), http.NewCrossOriginProtection(), "/deploy", publicOrigin, strategy)
					req := httptest.NewRequest(http.MethodPost, requestURL, strings.NewReader("{}"))
					for key, val := range map[string]string{
						"Origin": tt.requestOrigin, "Sec-Fetch-Site": tt.fetchSite, "X-Forwarded-Proto": tt.forwardedProto,
						"X-Swarm-Deploy-Action": tt.action, "Content-Type": tt.mediaType,
					} {
						if val != "" {
							req.Header.Set(key, val)
						}
					}
					want, code := tt.want, tt.code
					if tt.name == "mismatched forwarded scheme" && strategy == config.AuthenticationStrategyAuthProxy {
						want, code = 403, "forbidden"
					}
					rec := httptest.NewRecorder()
					handler.ServeHTTP(rec, req)
					assert.Equal(t, want, rec.Code)
					assert.Equal(t, want == 204, called)
					if code != "" {
						assert.Equal(t, jsonType, rec.Header().Get("Content-Type"))
						assert.Contains(t, rec.Body.String(), `"error_code":"`+code+`"`)
						assert.Contains(t, rec.Body.String(), `"error_message":"`)
					}
				})
			}
		})
	}
}

func TestProtectCronPostsPassesOtherRoutes(t *testing.T) {
	for _, tt := range []struct{ method, path string }{
		{http.MethodGet, "/deploy/api/v1/cron/jobs"},
		{http.MethodPost, "/deploy/api/v1/cron-like"},
		{http.MethodPost, "/deploy/api/v1/other"},
		{http.MethodPost, "/other/api/v1/cron/jobs/test/runs"},
	} {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			handler := ProtectCronPosts(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}), http.NewCrossOriginProtection(), "/deploy", nil, config.AuthenticationStrategyNone)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			assert.Equal(t, http.StatusNoContent, rec.Code)
		})
	}
}
