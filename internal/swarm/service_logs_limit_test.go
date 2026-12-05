package swarm

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServiceLogsAppliesLimitAcrossInterleavedTaskStreams(t *testing.T) {
	lines := []string{
		"2026-12-05T02:00:01Z task-a oldest",
		"2026-12-05T02:00:04.1Z task-a newest",
		"2026-12-05T02:00:02Z task-b old",
		"2026-12-05T02:00:04Z task-b new",
		"2026-12-05T02:00:04.010Z task-c newer",
		"2026-12-05T02:00:03Z task-c middle",
	}
	for _, tc := range []struct {
		name  string
		limit int
		tail  string
		want  []string
	}{
		{"global limit", 3, "3", []string{lines[3], lines[4], lines[1]}},
		{"default limit", 0, "200", []string{lines[0], lines[2], lines[5], lines[3], lines[4], lines[1]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				assert.Equal(t, "/v1.48/services/core_api/logs", req.URL.Path)
				assert.Equal(t, tc.tail, req.URL.Query().Get("tail"))
				assert.Equal(t, "1", req.URL.Query().Get("timestamps"))
				_, err := w.Write(encodeDockerLogFrame(dockerStdoutStreamID, []byte(strings.Join(lines, "\n")+"\n")))
				assert.NoError(t, err)
			}))
			t.Cleanup(server.Close)
			manager := newServiceManager(newTestDockerClient(t, server))
			result, err := manager.Logs(t.Context(), NewServiceReference("core", "api"), ServiceLogsOptions{Limit: tc.limit})
			require.NoError(t, err)
			assert.Equal(t, tc.want, result.Lines)
			assert.False(t, result.Truncated, "line count limiting must not claim byte truncation")
		})
	}
}

func TestLatestServiceLogLinesRejectsInvalidTimestampWithoutExposingContent(t *testing.T) {
	_, err := latestServiceLogLines([]string{"sensitive-log-text without a timestamp"}, 5)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "sensitive-log-text")
}
