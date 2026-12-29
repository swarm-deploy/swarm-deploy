package handlers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/ogen-go/ogen/ogenerrors"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/httpresponse"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

type statusError = httpresponse.StatusError

func withStatusError(status int, code faults.Code, message string, cause error) error {
	return httpresponse.WithCode(status, code, message, cause)
}

// NewError converts operation failures to the shared OpenAPI default response.
func (*handler) NewError(ctx context.Context, err error) *generated.APIErrorStatusCode {
	return classifyError(ctx, err).APIError()
}

// HandleHTTPError handles failures outside the operation, including ogen request decoding.
func HandleHTTPError(ctx context.Context, w http.ResponseWriter, _ *http.Request, err error) {
	httpresponse.WriteError(w, classifyError(ctx, err))
}

func classifyError(ctx context.Context, err error) *statusError {
	var failure *statusError
	if errors.As(err, &failure) {
		return failure
	}
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		return httpresponse.WithCode(http.StatusRequestEntityTooLarge, "request_too_large",
			fmt.Sprintf("Request body exceeds %d bytes.", limit.Limit), err)
	}
	status := ogenerrors.ErrorCode(err)
	var code faults.Code
	switch status {
	case http.StatusBadRequest:
		code = "invalid_argument"
	case http.StatusUnauthorized:
		code = "unauthorized"
	case http.StatusForbidden:
		code = "forbidden"
	case http.StatusUnsupportedMediaType:
		code = "unsupported_media_type"
	case http.StatusNotImplemented:
		code = "not_implemented"
	default:
		// ogen records only the encoded response. Keep the original diagnostic
		// for unmapped failures, without logging explicitly handled errors twice.
		failure = internalError(err, http.StatusText(http.StatusInternalServerError))
		slog.ErrorContext(ctx, "unexpected HTTP operation failure",
			"status", failure.StatusCode(), "err", faults.SafeDiagnostic(err))
		return failure
	}
	return httpresponse.WithCode(status, code, http.StatusText(status), err)
}

// HandleNotFound is scoped to the API mount, leaving UI routing untouched.
func HandleNotFound(w http.ResponseWriter, _ *http.Request) {
	httpresponse.WriteError(w, httpresponse.WithCode(http.StatusNotFound, "not_found", "API route not found", nil))
}

// HandleMethodNotAllowed preserves ogen's OPTIONS and Allow semantics.
func HandleMethodNotAllowed(w http.ResponseWriter, r *http.Request, allowed string) {
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Allow", allowed)
	httpresponse.WriteError(w, httpresponse.WithCode(http.StatusMethodNotAllowed,
		"method_not_allowed", "Method not allowed", nil))
}

func internalError(err error, message string) *statusError {
	var unavailable *swarm.DockerUnavailableError
	if errors.As(err, &unavailable) {
		return httpresponse.WithCode(http.StatusServiceUnavailable, "docker_unavailable", "Docker API is unavailable", err)
	}
	return httpresponse.WithCode(http.StatusInternalServerError, "internal_error", message, err)
}
