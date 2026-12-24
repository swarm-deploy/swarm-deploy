package webserver

import (
	"net/http"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
)

// Leave room for JSON escaping and envelope overhead beyond the decoded chat limit.
const assistantRequestBodyMaxBytes = 1024 * 1024

func withAssistantRequestBodyLimit(next http.Handler, router *generated.Server) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if route, ok := router.FindPath(r.Method, r.URL); ok {
			switch route.OperationID() {
			case "assistantChat", "cancelAssistantChat":
				// Bound the reader, including requests with an unknown Content-Length,
				// before ogen reads the complete body and decodes JSON.
				r.Body = http.MaxBytesReader(w, r.Body, assistantRequestBodyMaxBytes)
			}
		}
		next.ServeHTTP(w, r)
	})
}
