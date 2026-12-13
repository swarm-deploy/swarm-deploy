// Package cronhttp defines shared HTTP response and route handling for the Cron API.
package cronhttp

import (
	"encoding/json"
	"net/http"
	"strings"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
)

const apiPrefix = "/api/v1/cron/"

// Matches reports whether the request is under the mounted Cron API.
func Matches(r *http.Request, basePath string) bool {
	return strings.HasPrefix(r.URL.Path, strings.TrimRight(basePath, "/")+apiPrefix)
}

// IsPost reports whether the request targets a Cron POST route.
func IsPost(r *http.Request, basePath string) bool {
	return r.Method == http.MethodPost && Matches(r, basePath)
}

// WriteError writes the structured Cron API error envelope.
func WriteError(w http.ResponseWriter, status int, body generated.CronError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(&body)
}

// Reject writes a Cron error for a request rejected before a controller call.
func Reject(w http.ResponseWriter, status int, code, message string) {
	WriteError(w, status, generated.CronError{ErrorCode: code, ErrorMessage: message})
}
