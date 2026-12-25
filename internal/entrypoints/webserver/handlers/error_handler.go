package handlers

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"

	"github.com/ogen-go/ogen/ogenerrors"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/httpresponse"
)

type statusError = httpresponse.StatusError

func withStatusError(code int, err error) error {
	return httpresponse.WithStatus(code, err)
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
		code = sErr.StatusCode()
	}

	message := err.Error()
	var bodyLimit *http.MaxBytesError
	if errors.As(err, &bodyLimit) {
		code = http.StatusRequestEntityTooLarge
		message = fmt.Sprintf("Request body exceeds %d bytes.", bodyLimit.Limit)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if code == http.StatusRequestEntityTooLarge {
		_ = json.MarshalWrite(w, generated.ErrorResponse{
			ErrorCode:    "request_too_large",
			ErrorMessage: message,
		})
		return
	}
	_ = json.MarshalEncode(jsontext.NewEncoder(w, jsontext.EscapeForHTML(true), jsontext.EscapeForJS(true),
		jsontext.AllowInvalidUTF8(true)), map[string]string{
		"error_message": message,
	})
}
