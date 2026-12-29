package middlewares

import (
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
)

func Recovery(next http.Handler, basePath string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writer := &lRespWriter{ResponseWriter: w}
		defer func() {
			if err := recover(); err != nil {
				slog.ErrorContext(r.Context(),
					"[webserver] recovered from panic",
					slog.Any("err", err),
					slog.Any("stack", stacktrace()),
				)

				if writer.statusCode == 0 {
					writeFailure(w, r, basePath, http.StatusInternalServerError, "internal_error", "Internal Server Error")
				}
			}
		}()

		next.ServeHTTP(writer, r)
	})
}

func stacktrace() []string {
	stack := strings.ReplaceAll(string(debug.Stack()), "\t", "")
	stackRows := strings.Split(stack, "\n")

	return stackRows
}
