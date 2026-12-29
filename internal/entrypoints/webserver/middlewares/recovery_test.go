package middlewares

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRecoveryRespectsCommittedAPIResponses(t *testing.T) {
	t.Parallel()
	handler := Recovery(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/base/api/logs" {
			_, _ = w.Write([]byte("partial output"))
		}
		panic("private diagnostic")
	}), "/base")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/base/api/config", nil))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.JSONEq(t, `{"error_code":"internal_error","error_message":"Internal Server Error"}`, rec.Body.String())

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/base/api/logs", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "partial output", rec.Body.String())
}
