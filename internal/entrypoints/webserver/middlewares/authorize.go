package middlewares

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/authenticator"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/cronhttp"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
)

const (
	authSessionCookieName  = "swarm_deploy_auth_session"
	authSessionCookieValue = "1"
)

func Authorize(
	next http.Handler,
	auth authenticator.Authenticator,
	eventDispatcher dispatcher.Dispatcher,
	cookiePath string,
) http.Handler {
	if auth == nil {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		slog.InfoContext(req.Context(), "[security] authorizing request")

		user, authenticated := auth.Authenticate(req)
		if cronhttp.IsPost(req, cookiePath) && (!authenticated || strings.TrimSpace(user.Name) == "") {
			rejectCronPost(w, req, http.StatusForbidden, "forbidden", "authenticated operator is required")
			return
		}
		if authenticated {
			req = req.WithContext(security.ContextWithUser(req.Context(), user))

			slog.InfoContext(req.Context(), "[security] request authorized")
			if !hasActiveAuthSession(req) {
				if err := eventDispatcher.Publish(req.Context(), &events.UserAuthenticated{Username: user.Name}); err != nil {
					slog.ErrorContext(req.Context(), "persist authentication event", "err", err)
					http.Error(w, "event persistence unavailable", http.StatusServiceUnavailable)
					return
				}
				setActiveAuthSession(w, cookiePath)
			}

			next.ServeHTTP(w, req)
			return
		}

		slog.InfoContext(req.Context(), "[security] request rejected")
		auth.Challenge(w)
	})
}

func hasActiveAuthSession(r *http.Request) bool {
	cookie, err := r.Cookie(authSessionCookieName)
	if err != nil {
		return false
	}

	return cookie.Value == authSessionCookieValue
}

func setActiveAuthSession(w http.ResponseWriter, cookiePath string) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure would break configured HTTP endpoints.
		Name:     authSessionCookieName,
		Value:    authSessionCookieValue,
		Path:     cookiePath,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}
