package tools

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDecodeToolPayloadRejectsUnknownFilter(t *testing.T) {
	for _, payload := range []any{
		`{"deployment_id":"actual-id"}`,
		[]byte(`{"deployment_id":"actual-id"}`),
		map[string]any{"deployment_id": "actual-id"},
	} {
		_, err := decodeToolRequestPayload(payload, deploymentListRequest{})
		require.ErrorContains(t, err, "deployment_id")
	}
	value, err := decodeToolRequestPayload(`{"stack":"test","limit":2}`, deploymentListRequest{})
	require.NoError(t, err)
	require.Equal(t, "test", value.(deploymentListRequest).Stack)
}
