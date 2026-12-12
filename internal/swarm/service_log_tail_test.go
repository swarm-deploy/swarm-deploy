package swarm

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTailBufferKeepsExactLastBytes(t *testing.T) {
	buffer := newTailBuffer(4)
	_, err := buffer.Write([]byte{0, 1, 2})
	require.NoError(t, err)
	_, err = buffer.Write([]byte{3, 4, 5})
	require.NoError(t, err)
	assert.Equal(t, []byte{2, 3, 4, 5}, buffer.Bytes())
	assert.True(t, buffer.Truncated())
}

func TestServiceManagerLogTailStreamsDockerFrames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, err := w.Write(append(
			encodeDockerLogFrame(dockerStdoutStreamID, []byte("first")),
			encodeDockerLogFrame(dockerStderrStreamID, []byte("second"))...,
		))
		require.NoError(t, err, "write Docker log frames")
	}))
	t.Cleanup(server.Close)
	manager := newServiceManager(newTestDockerClient(t, server))

	logs, truncated, err := manager.LogTail(t.Context(), "service-id", 5)

	require.NoError(t, err, "read service log tail")
	assert.Equal(t, []byte("econd"), logs, "unexpected bounded log tail")
	assert.True(t, truncated, "combined frames must exceed the tail limit")
}

func TestServiceManagerLogTailRejectsDaemonError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, err := w.Write(append(
			encodeDockerLogFrame(dockerStdoutStreamID, []byte("partial output\n")),
			encodeDockerLogFrame(3, []byte("node unavailable"))...,
		))
		require.NoError(t, err, "write Docker log frames")
	}))
	t.Cleanup(server.Close)
	manager := newServiceManager(newTestDockerClient(t, server))

	logs, truncated, err := manager.LogTail(t.Context(), "service-id", 64)

	require.ErrorContains(t, err, "error from daemon in stream: node unavailable")
	assert.Nil(t, logs, "failed collection must not return successful logs")
	assert.False(t, truncated, "failed collection must not report a successful truncated tail")
}
