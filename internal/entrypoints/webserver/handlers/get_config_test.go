package handlers

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
)

func TestGetUIConfig(t *testing.T) {
	testCases := []struct {
		name       string
		linkFields map[string]string
		wantJSON   string
	}{
		{
			name:       "configured links",
			linkFields: map[string]string{"trace-id": "http://tracer.example/{value}"},
			wantJSON:   `{"web":{"ui":{"cronEnabled":false,"logViewer":{"linkFields":{"trace-id":"http://tracer.example/{value}"}}}}}`,
		},
		{
			name:     "empty links",
			wantJSON: `{"web":{"ui":{"cronEnabled":false,"logViewer":{"linkFields":{}}}}}`,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			h := &handler{uiConfig: config.WebUISpec{LogViewer: config.LogViewerSpec{LinkFields: tc.linkFields}}}
			response, err := h.GetConfig(t.Context())
			require.NoError(t, err)
			encoded, err := json.Marshal(response)
			require.NoError(t, err)
			assert.JSONEq(t, tc.wantJSON, string(encoded))
		})
	}
}
