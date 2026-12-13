package middlewares

import (
	"log/slog"
	"mime"
	"net/http"
	"net/url"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/cronhttp"
)

// ProtectCronPosts enforces browser origin and request-format checks on Cron mutations.
func ProtectCronPosts(
	next http.Handler, protection *http.CrossOriginProtection, basePath string, origin *url.URL, authStrategy string,
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !cronhttp.IsPost(r, basePath) {
			next.ServeHTTP(w, r)
			return
		}

		switch {
		case protection.Check(r) != nil || !cronOriginAllowed(r, origin, authStrategy):
			rejectCronPost(w, r, http.StatusForbidden, "forbidden", "request origin is forbidden")
		case !cronActionAllowed(r):
			rejectCronPost(w, r, http.StatusForbidden, "forbidden", "X-Swarm-Deploy-Action must be cron")
		default:
			mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || mediaType != "application/json" {
				rejectCronPost(w, r, http.StatusUnsupportedMediaType, "unsupported_media_type",
					"Content-Type must be application/json")
				return
			}
			next.ServeHTTP(w, r)
		}
	})
}

func cronActionAllowed(r *http.Request) bool {
	action := r.Header.Values("X-Swarm-Deploy-Action")
	return len(action) == 1 && action[0] == "cron"
}

func cronOriginAllowed(r *http.Request, configured *url.URL, authStrategy string) bool {
	values := r.Header.Values("Origin")
	if len(values) == 0 {
		return true
	}
	if len(values) != 1 {
		return false
	}
	origin, err := url.Parse(values[0])
	if err != nil || (origin.Scheme != "https" && origin.Scheme != "http") || origin.Host == "" ||
		origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" {
		return false
	}
	if configured != nil {
		return origin.Scheme == configured.Scheme && origin.Host == configured.Host
	}

	if origin.Host != r.Host {
		return false
	}
	forwarded := r.Header.Values("X-Forwarded-Proto")
	if authStrategy == config.AuthenticationStrategyAuthProxy && len(forwarded) > 0 {
		return len(forwarded) == 1 && origin.Scheme == forwarded[0]
	}
	return true
}

func rejectCronPost(w http.ResponseWriter, r *http.Request, status int, code, reason string) {
	slog.WarnContext(r.Context(), "cron mutation rejected", "status", status, "error_code", code, "reason", reason)
	cronhttp.Reject(w, status, code, reason)
}
