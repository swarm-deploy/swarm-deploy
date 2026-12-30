package webserver

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
)

func TestAPIRequestBodyLimitBeforeJSONDecode(t *testing.T) {
	for _, basePath := range []string{"/", "/swarm"} {
		t.Run(basePath, func(t *testing.T) {
			app := newTestApplication(t, config.WebSpec{Address: ":0", BasePath: basePath}, config.LanguageEnglish)
			for _, tc := range []struct {
				name, method, path, body string
				acceptedStatus           int
			}{
				{"scale", http.MethodPut, "/api/v1/swarm/services/s/replicas", `{"replicas":-1}`, http.StatusBadRequest},
				{"chat", http.MethodPost, "/api/v1/assistant/chat", `{"message":"hi"}`, http.StatusOK},
				{"cancel", http.MethodPost, "/api/v1/assistant/chats/c/cancel", `{"request_id":"r"}`, http.StatusNotFound},
				{"escaped cancel", http.MethodPost, "/api/v1/assistant/chats/c%2Fescaped/cancel", `{"request_id":"r"}`, http.StatusNotFound},
			} {
				for _, size := range []struct {
					name    string
					extra   int
					chunked bool
				}{
					{"at-limit", 0, false},
					{"at-limit-chunked", 0, true},
					{"one-byte-over", 1, false},
					{"one-byte-over-chunked", 1, true},
					{"oversized", 64 * 1024, false},
					{"oversized-chunked", 64 * 1024, true},
				} {
					t.Run(tc.name+"/"+size.name, func(t *testing.T) {
						// Whitespace keeps decoded fields small while making the raw body large.
						body := strings.NewReader(tc.body + strings.Repeat(" ", (1<<20)-len(tc.body)+size.extra))
						req := httptest.NewRequest(tc.method, strings.TrimSuffix(basePath, "/")+tc.path, body)
						req.Header.Set("Content-Type", "application/json")
						if size.chunked {
							req.ContentLength = -1
							req.TransferEncoding = []string{"chunked"}
						}
						rec := httptest.NewRecorder()
						app.server.Handler.ServeHTTP(rec, req)
						if size.extra == 0 {
							assert.Equal(t, tc.acceptedStatus, rec.Code, rec.Body.String())
							return
						}
						require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
						assert.GreaterOrEqual(t, body.Len(), size.extra-1, "read at most the limit plus one byte")
					})
				}
			}
		})
	}
}

func TestAPIRequestBodyLimitPreservesAuthentication(t *testing.T) {
	web := config.WebSpec{Address: ":0", BasePath: "/swarm"}
	web.Security.Authentication.AuthProxy.LoginHeader = "X-Remote-User"
	app := newTestApplication(t, web, config.LanguageEnglish)
	body := strings.NewReader(strings.Repeat(" ", apiRequestBodyMaxBytes+1))
	req := httptest.NewRequest(http.MethodPost, "/swarm/api/v1/assistant/chat", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	app.server.Handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, apiRequestBodyMaxBytes+1, body.Len(), "reject before reading the body")
}

func TestAPIRequestBodyLimitAllOperations(t *testing.T) {
	app := newTestApplication(t, config.WebSpec{Address: ":0", BasePath: "/"}, config.LanguageEnglish)
	// Oversized malformed JSON must be rejected before decoding or calling any service.
	body := strings.Repeat("x", apiRequestBodyMaxBytes+1)
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/assistant/chat"},
		{http.MethodPost, "/api/v1/assistant/chats/c/cancel"},
		{http.MethodPut, "/api/v1/assistant/chats/c/read"},
		{http.MethodPut, "/api/v1/assistant/chats/c/title"},
		{http.MethodPost, "/api/v1/secrets"},
		{http.MethodPost, "/api/v1/secret-managers/stack/service/secrets"},
		{http.MethodPost, "/api/v1/nodes/node/labels"},
		{http.MethodPut, "/api/v1/nodes/node/labels/key"},
		{http.MethodPut, "/api/v1/swarm/services/service/replicas"},
		{http.MethodPut, "/api/v1/stacks/stack/sync-pause"},
		{http.MethodPut, "/api/v1/stacks/stack/services/service/sync-pause"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			app.server.Handler.ServeHTTP(rec, req)
			require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			var failure generated.ErrorResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &failure))
			assert.Equal(t, "request_too_large", failure.ErrorCode)
			assert.Equal(t, "Request body exceeds 1048576 bytes.", failure.ErrorMessage)
		})
	}
}

func TestAPIRequestBodyLimitClient(t *testing.T) {
	app := newTestApplication(t, config.WebSpec{Address: ":0", BasePath: "/"}, config.LanguageEnglish)
	server := httptest.NewTestServer(t, app.server.Handler)

	client, err := generated.NewClient("http://swarm.invalid", generated.WithClient(server.Client()))
	require.NoError(t, err)

	secret, err := client.CreateSecret(t.Context(), &generated.CreateSecretRequest{
		Name: "db", Value: strings.Repeat("x", apiRequestBodyMaxBytes),
	})
	require.NoError(t, err)
	require.IsType(t, &generated.ErrorResponse{}, secret)
	assert.Equal(t, "request_too_large", secret.(*generated.ErrorResponse).ErrorCode)

	chat, err := client.AssistantChat(t.Context(), &generated.AssistantChatRequest{
		Message: generated.NewOptString(strings.Repeat("x", 64*1024+1)),
	})
	require.NoError(t, err)
	require.IsType(t, &generated.AssistantChatRequestEntityTooLarge{}, chat)
	assert.Equal(t, "request_too_large", chat.(*generated.AssistantChatRequestEntityTooLarge).ErrorCode)
}
