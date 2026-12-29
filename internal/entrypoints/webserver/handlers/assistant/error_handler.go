package assistant

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/ogen-go/ogen/ogenerrors"
	"github.com/ogen-go/ogen/validate"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/httpresponse"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
)

func (h *Handler) internalError(key string, err error) error {
	return httpresponse.WithCode(http.StatusInternalServerError, "internal_error", h.localizer.Text(key), err)
}

// LocalizedHTTPErrorHandler localizes assistant request decoding failures.
func LocalizedHTTPErrorHandler(localizer *texts.Localizer, fallback generated.ErrorHandler) generated.ErrorHandler {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, err error) {
		var decode *ogenerrors.DecodeRequestError
		if errors.As(err, &decode) && decode.OperationID() == "assistantChat" {
			if path := assistantContextDecodePath(decode.Err); path != "" {
				// Ogen records this error after the handler returns.
				decode.Err = errors.New("invalid assistant message context")
				httpresponse.WriteError(w, httpresponse.WithCode(http.StatusBadRequest, "invalid_context",
					localizer.Format("http.invalid_context", map[string]any{"Path": path}), decode))
				return
			}
		}
		fallback(ctx, w, r, err)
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
