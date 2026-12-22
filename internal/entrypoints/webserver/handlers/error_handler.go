package handlers

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/ogen-go/ogen/ogenerrors"
	"github.com/ogen-go/ogen/validate"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
)

type statusError struct {
	code int
	err  error
}

func (e *statusError) Error() string {
	return e.err.Error()
}

func (e *statusError) Unwrap() error {
	return e.err
}

func withStatusError(code int, err error) error {
	return &statusError{
		code: code,
		err:  err,
	}
}

func HandleHTTPError(ctx context.Context, w http.ResponseWriter, r *http.Request, err error) {
	var cronErr *cronHTTPError
	if errors.As(err, &cronErr) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(cronErr.status)
		_ = json.MarshalEncode(jsontext.NewEncoder(w, jsontext.EscapeForHTML(true), jsontext.EscapeForJS(true),
			jsontext.AllowInvalidUTF8(true)), &cronErr.body)
		return
	}
	code := ogenerrors.ErrorCode(err)
	var sErr *statusError
	if errors.As(err, &sErr) {
		code = sErr.code
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.MarshalEncode(jsontext.NewEncoder(w, jsontext.EscapeForHTML(true), jsontext.EscapeForJS(true),
		jsontext.AllowInvalidUTF8(true)), map[string]string{
		"error_message": err.Error(),
	})
}

// LocalizedHTTPErrorHandler localizes attachment-specific decoding failures.
func LocalizedHTTPErrorHandler(localizer *texts.Localizer) generated.ErrorHandler {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, err error) {
		var decode *ogenerrors.DecodeRequestError
		if errors.As(err, &decode) && decode.OperationID() == "assistantChat" {
			if path := assistantContextDecodePath(decode.Err); path != "" {
				// Ogen records this error after the handler returns.
				decode.Err = errors.New("invalid assistant message context")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.MarshalWrite(w, generated.ErrorResponse{
					ErrorCode:    "invalid_context",
					ErrorMessage: localizer.Format("http.invalid_context", map[string]any{"Path": path}),
				})
				return
			}
		}
		HandleHTTPError(ctx, w, r, err)
	}
}

var contextIndex = regexp.MustCompile(`^\[[0-9]+\]$`)

func assistantContextDecodePath(err error) string {
	// ogen wraps structural errors with the JSON field but omits array indices.
	var body *ogenerrors.DecodeBodyError
	if errors.As(err, &body) {
		for cause := body.Err; cause != nil; cause = errors.Unwrap(cause) {
			if strings.HasPrefix(cause.Error(), `decode field "context":`) {
				return "context"
			}
		}
		return ""
	}
	var fields *validate.Error
	if !errors.As(err, &fields) {
		return ""
	}
	for _, field := range fields.Fields {
		if field.Name == "context" {
			return "context" + contextValidationPath(field.Error)
		}
	}
	return ""
}

func contextValidationPath(err error) string {
	var fields *validate.Error
	if !errors.As(err, &fields) || len(fields.Fields) == 0 {
		return ""
	}
	field := fields.Fields[0]
	if contextIndex.MatchString(field.Name) {
		return field.Name + contextValidationPath(field.Error)
	}
	switch field.Name {
	case "params", "type", "stack", "service", "deployment_id", "attempt_id", "commit",
		"alert_id", "node_id", "task_id", "secret_name", "network_name", "page":
		return "." + field.Name + contextValidationPath(field.Error)
	default:
		return ""
	}
}
