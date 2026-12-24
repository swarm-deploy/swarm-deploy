package webserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
)

func TestAssistantRequestBodyLimitBeforeJSONDecode(t *testing.T) {
	for _, basePath := range []string{"/", "/swarm"} {
		t.Run(basePath, func(t *testing.T) {
			app := newTestApplication(t, config.WebSpec{Address: ":0", BasePath: basePath}, config.LanguageEnglish)
			for _, tc := range []struct {
				name, path, body string
				acceptedStatus   int
			}{
				{"chat", "/api/v1/assistant/chat", `{"message":"hi"}`, http.StatusOK},
				{"cancel", "/api/v1/assistant/chats/c/cancel", `{"request_id":"r"}`, http.StatusNotFound},
				{"escaped cancel", "/api/v1/assistant/chats/c%2Fescaped/cancel", `{"request_id":"r"}`, http.StatusNotFound},
			} {
				for _, extra := range []int{0, 64 * 1024} {
					for _, unknownLength := range []bool{false, true} {
						t.Run(tc.name+"/"+testBodyLimitName(extra, unknownLength), func(t *testing.T) {
							// Whitespace keeps decoded fields small while making the raw body large.
							body := strings.NewReader(tc.body + strings.Repeat(" ", assistantRequestBodyMaxBytes-len(tc.body)+extra))
							req := httptest.NewRequest(http.MethodPost, strings.TrimSuffix(basePath, "/")+tc.path, body)
							req.Header.Set("Content-Type", "application/json")
							if unknownLength {
								req.ContentLength = -1
								req.TransferEncoding = []string{"chunked"}
							}
							rec := httptest.NewRecorder()
							app.server.Handler.ServeHTTP(rec, req)
							if extra == 0 {
								assert.Equal(t, tc.acceptedStatus, rec.Code, rec.Body.String())
								return
							}
							require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
							assert.Contains(t, rec.Body.String(), `"error_code":"request_too_large"`)
							assert.GreaterOrEqual(t, body.Len(), extra-1, "read at most the limit plus one byte")
						})
					}
				}
			}
		})
	}
}

func TestAssistantRequestBodyLimitPreservesAuthentication(t *testing.T) {
	web := config.WebSpec{Address: ":0", BasePath: "/swarm"}
	web.Security.Authentication.AuthProxy.LoginHeader = "X-Remote-User"
	app := newTestApplication(t, web, config.LanguageEnglish)
	body := strings.NewReader(strings.Repeat(" ", assistantRequestBodyMaxBytes+1))
	req := httptest.NewRequest(http.MethodPost, "/swarm/api/v1/assistant/chat", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	app.server.Handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, assistantRequestBodyMaxBytes+1, body.Len(), "reject before reading the body")
}

func testBodyLimitName(extra int, unknownLength bool) string {
	name := "at-limit"
	if extra > 0 {
		name = "oversized"
	}
	if unknownLength {
		name += "/unknown-length"
	}
	return name
}
