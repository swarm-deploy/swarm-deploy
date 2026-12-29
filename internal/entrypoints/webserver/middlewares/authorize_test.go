package middlewares

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/authenticator"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
	"go.uber.org/mock/gomock"
	"go.yaml.in/yaml/v3"
)

type fakeAuthenticator struct {
	authenticateResult bool
	challenged         bool
}

func (f *fakeAuthenticator) Authenticate(_ *http.Request) (security.User, bool) {
	return security.User{
		Name: "admin",
	}, f.authenticateResult
}

func (f *fakeAuthenticator) Challenge(_ http.ResponseWriter) {
	f.challenged = true
}

func TestAuthorizeDispatchesUserAuthenticatedEventOnSessionStart(t *testing.T) {
	auth := &fakeAuthenticator{authenticateResult: true}
	eventsCapture := dispatcher.NewMockDispatcher(gomock.NewController(t))
	var captured []events.Event
	eventsCapture.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, e events.Event) error { captured = append(captured, e); return nil }).AnyTimes()
	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusNoContent)
	})

	handler := Authorize(next, auth, eventsCapture, "/infrastructure/swarm")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/stacks", nil)
	req.SetBasicAuth("admin", "secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	require.True(t, nextCalled, "expected next handler to be called")
	require.Len(t, captured, 1, "expected one event")
	require.Len(t, rec.Result().Cookies(), 1, "expected session cookie to be set")
	assert.Equal(t, authSessionCookieName, rec.Result().Cookies()[0].Name, "expected session cookie name")
	assert.Equal(t, "/infrastructure/swarm", rec.Result().Cookies()[0].Path, "expected base path cookie scope")

	dispatchedEvent, ok := captured[0].(*events.UserAuthenticated)
	require.True(t, ok, "expected user authenticated event")
	assert.Equal(t, "admin", dispatchedEvent.Username, "expected username from basic auth")
}

func TestAuthorizeSkipsDispatchInActiveSession(t *testing.T) {
	auth := &fakeAuthenticator{authenticateResult: true}
	eventsCapture := dispatcher.NewMockDispatcher(gomock.NewController(t))
	var captured []events.Event
	eventsCapture.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, e events.Event) error { captured = append(captured, e); return nil }).AnyTimes()
	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusNoContent)
	})

	handler := Authorize(next, auth, eventsCapture, "/")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/stacks", nil)
	req.SetBasicAuth("admin", "secret")
	req.AddCookie(&http.Cookie{
		Name:  authSessionCookieName,
		Value: authSessionCookieValue,
		Path:  "/",
	})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	require.True(t, nextCalled, "expected next handler to be called")
	assert.Len(t, captured, 0, "expected no event for active session")
	assert.Len(t, rec.Result().Cookies(), 0, "expected no extra cookies")
}

func TestAuthorizeChallengesWhenAuthenticationFailed(t *testing.T) {
	auth := &fakeAuthenticator{authenticateResult: false}
	eventsCapture := dispatcher.NewMockDispatcher(gomock.NewController(t))
	var captured []events.Event
	eventsCapture.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, e events.Event) error { captured = append(captured, e); return nil }).AnyTimes()
	nextCalled := false
	next := http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		nextCalled = true
	})

	handler := Authorize(next, auth, eventsCapture, "/")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	assert.False(t, nextCalled, "expected next handler to stay untouched")
	assert.True(t, auth.challenged, "expected authentication challenge")
	assert.Len(t, captured, 0, "expected no dispatched events")
}

func TestAuthorizeDoesNotExposeDeploymentEndpointsWithoutAuthentication(t *testing.T) {
	for _, path := range []string{
		"/api/v1/deployments/deployment/attempts/attempt/init-jobs/1/logs",
		"/api/v1/stacks/app/deployments/activity",
	} {
		t.Run(path, func(t *testing.T) {
			auth := &fakeAuthenticator{authenticateResult: false}
			eventsCapture := dispatcher.NewMockDispatcher(gomock.NewController(t))
			eventsCapture.EXPECT().Publish(gomock.Any(), gomock.Any()).AnyTimes()
			nextCalled := false
			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				nextCalled = true
				_, _ = w.Write([]byte("protected deployment data"))
			})

			handler := Authorize(next, auth, eventsCapture, "/")
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))

			assert.False(t, nextCalled)
			assert.True(t, auth.challenged)
			assert.Equal(t, http.StatusUnauthorized, recorder.Code)
			assert.JSONEq(t, `{"error_code":"unauthorized","error_message":"Unauthorized"}`, recorder.Body.String())
		})
	}
}

func TestAuthorizeAuthProxyChecksDirectPeer(t *testing.T) {
	const proxies = "[192.0.2.7, 198.51.100.0/24, '2001:db8::1', '2001:db8:1::/64']"
	for _, tt := range []struct {
		name, trusted, remote, login string
		status                       int
	}{
		{"empty list", "[]", "203.0.113.1:80", "dev", http.StatusNoContent},
		{"IPv4 host", proxies, "192.0.2.7:8080", "dev", http.StatusNoContent},
		{"mapped IPv4", proxies, "[::ffff:192.0.2.7]:80", "dev", http.StatusNoContent},
		{"mapped subnet", "['::ffff:192.0.2.0/120']", "192.0.2.7:80", "dev", http.StatusNoContent},
		{"IPv4 subnet", proxies, "198.51.100.21:443", "dev", http.StatusNoContent},
		{"IPv6 host", proxies, "[2001:db8::1]:80", "dev", http.StatusNoContent},
		{"IPv6 subnet", proxies, "[2001:db8:1::2]:80", "dev", http.StatusNoContent},
		{"other IPv4 host", proxies, "192.0.2.8:80", "dev", http.StatusUnauthorized},
		{"outside IPv6 subnet", proxies, "[2001:db8:2::1]:80", "dev", http.StatusUnauthorized},
		{"malformed peer", proxies, "192.0.2.7:invalid", "dev", http.StatusUnauthorized},
		{"missing peer", proxies, "", "dev", http.StatusUnauthorized},
		{"blank login", proxies, "192.0.2.7:80", " ", http.StatusUnauthorized},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var cfg config.AuthenticationSpec
			data := "authProxy:\n  loginHeader: X-User\n  trustedProxies: " + tt.trusted
			require.NoError(t, yaml.Unmarshal([]byte(data), &cfg))
			auth, err := authenticator.Create(cfg)
			require.NoError(t, err)
			eventBus := dispatcher.NewMockDispatcher(gomock.NewController(t))
			if tt.status == http.StatusNoContent {
				eventBus.EXPECT().Publish(gomock.Any(), &events.UserAuthenticated{Username: "dev"})
			}
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				user, ok := security.UserFromContext(r.Context())
				require.True(t, ok)
				assert.Equal(t, "dev", user.Name)
				w.WriteHeader(http.StatusNoContent)
			})
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.remote
			req.Header.Set("X-User", tt.login)
			req.Header.Set("X-Forwarded-For", "192.0.2.7")
			req.Header.Set("X-Real-IP", "192.0.2.7")
			req.Header.Set("Forwarded", "for=192.0.2.7")
			rec := httptest.NewRecorder()
			Authorize(next, auth, eventBus, "/").ServeHTTP(rec, req)
			assert.Equal(t, tt.status, rec.Code)
		})
	}
}
