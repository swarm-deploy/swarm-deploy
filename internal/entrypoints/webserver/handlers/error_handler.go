package handlers

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"

	"github.com/ogen-go/ogen/ogenerrors"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/cronhttp"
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

// HandleHTTPError applies Cron enablement before reporting generated request errors.
func (h *handler) HandleHTTPError(ctx context.Context, w http.ResponseWriter, r *http.Request, err error) {
	if h.cron == nil && cronhttp.Matches(r, "") {
		err = cronDisabled()
	}
	HandleHTTPError(ctx, w, r, err)
}

func HandleHTTPError(ctx context.Context, w http.ResponseWriter, r *http.Request, err error) {
	if r != nil && cronhttp.Matches(r, "") {
		handleCronHTTPError(ctx, w, r, err)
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

func handleCronHTTPError(ctx context.Context, w http.ResponseWriter, r *http.Request, err error) {
	var failure *cronHTTPError
	if errors.As(err, &failure) {
		cronhttp.WriteError(w, failure.status, failure.body)
		return
	}
	failure = cronBadRequest("invalid Cron API request")
	switch ogenerrors.ErrorCode(err) {
	case http.StatusUnsupportedMediaType:
		failure = cronFailure(http.StatusUnsupportedMediaType, "unsupported_media_type",
			"Content-Type must be application/json")
	case http.StatusForbidden:
		failure = cronFailure(http.StatusForbidden, "forbidden", "request is forbidden")
	case http.StatusInternalServerError, http.StatusServiceUnavailable:
		failure = cronFailure(http.StatusServiceUnavailable, "cron_unavailable", "Cron Controller is unavailable")
	}
	if r.Method == http.MethodPost {
		slog.WarnContext(ctx, "cron mutation rejected", "status", failure.status, "error_code", failure.body.ErrorCode)
	}
	cronhttp.WriteError(w, failure.status, failure.body)
}
