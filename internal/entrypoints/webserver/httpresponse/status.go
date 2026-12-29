package httpresponse

import (
	"encoding/json/v2"
	"net/http"

	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/faults"
)

// StatusError carries the explicit public classification separately from the diagnostic cause.
type StatusError struct {
	status  int
	code    faults.Code
	message string
	cause   error
}

// WithCode exposes only the supplied public message. The cause remains available to errors.Is/As.
func WithCode(status int, code faults.Code, message string, cause error) *StatusError {
	return &StatusError{status: status, code: code, message: message, cause: cause}
}

func (e *StatusError) Error() string { return e.message }
func (e *StatusError) Unwrap() error { return e.cause }

// StatusCode returns the HTTP response status.
func (e *StatusError) StatusCode() int { return e.status }

// APIError builds the same error envelope for ogen and for middleware.
func (e *StatusError) APIError() *generated.APIErrorStatusCode {
	return &generated.APIErrorStatusCode{
		StatusCode: e.status,
		Response:   generated.ErrorResponse{ErrorCode: string(e.code), ErrorMessage: e.message},
	}
}

// WriteError handles failures outside the generated operation handlers.
func WriteError(w http.ResponseWriter, err *StatusError) {
	failure := err.APIError()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(failure.StatusCode)
	_ = json.MarshalWrite(w, &failure.Response)
}
