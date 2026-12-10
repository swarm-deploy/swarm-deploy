package analyzer

import (
	"context"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/recommendations/domain"
)

func TestServiceCapabilitiesAnalyzerAnalyze(t *testing.T) {
	now := time.Date(2026, time.September, 18, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name           string
		capAdd         string
		capDrop        string
		wantTypes      []domain.Type
		wantSeverities []domain.Severity
	}{
		{name: "no added capabilities"},
		{
			name:           "all capabilities",
			capAdd:         "[ALL]",
			wantTypes:      []domain.Type{domain.TypeServiceCapabilitiesAll},
			wantSeverities: []domain.Severity{domain.SeverityHigh},
		},
		{
			name:           "high risk capabilities",
			capAdd:         "[SYS_ADMIN, SYS_MODULE]",
			wantTypes:      []domain.Type{domain.TypeServiceCapabilitiesPrivileged},
			wantSeverities: []domain.Severity{domain.SeverityHigh},
		},
		{
			name:           "medium risk capabilities",
			capAdd:         "[NET_ADMIN, SYS_PTRACE, NET_RAW]",
			wantTypes:      []domain.Type{domain.TypeServiceCapabilitiesSensitive},
			wantSeverities: []domain.Severity{domain.SeverityMedium},
		},
		{
			name:    "ordinary narrow capability",
			capAdd:  "[NET_BIND_SERVICE]",
			capDrop: "[ALL]",
		},
		{
			name:           "mixed high and medium risk capabilities",
			capAdd:         "[sys_admin, net_raw]",
			wantTypes:      []domain.Type{domain.TypeServiceCapabilitiesPrivileged, domain.TypeServiceCapabilitiesSensitive},
			wantSeverities: []domain.Severity{domain.SeverityHigh, domain.SeverityMedium},
		},
		{
			name:           "prefixed high risk capability",
			capAdd:         "[CAP_SYS_ADMIN]",
			wantTypes:      []domain.Type{domain.TypeServiceCapabilitiesPrivileged},
			wantSeverities: []domain.Severity{domain.SeverityHigh},
		},
		{
			name:           "prefixed lower-case medium risk capability",
			capAdd:         "[cap_net_raw]",
			wantTypes:      []domain.Type{domain.TypeServiceCapabilitiesSensitive},
			wantSeverities: []domain.Severity{domain.SeverityMedium},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			raw := "services:\n  api:\n    image: api:1\n"
			if testCase.capAdd != "" {
				raw += "    cap_add: " + testCase.capAdd + "\n"
			}
			if testCase.capDrop != "" {
				raw += "    cap_drop: " + testCase.capDrop + "\n"
			}

			definition, err := compose.Parse([]byte(raw))
			require.NoError(t, err)
			analyzer := &ServiceCapabilitiesAnalyzer{now: func() time.Time { return now }}
			stack := recommendationTestStack(definition.Services...)

			recommendations := analyzer.Analyze(context.Background(), stack)

			require.Len(t, recommendations, len(testCase.wantTypes), "unexpected recommendation count")
			for index, recommendation := range recommendations {
				assert.Equal(t, testCase.wantTypes[index], recommendation.Type)
				assert.Equal(t, testCase.wantSeverities[index], recommendation.Severity)
				assert.Equal(t, domain.Subject{Stack: "payments", Service: "api"}, recommendation.Subject)
				assert.Equal(t, domain.Source{File: "compose.yaml", Digest: "compose-digest", Commit: "abc123"}, recommendation.Source)
				assert.Equal(t, now, recommendation.CreatedAt)
			}
		})
	}
}

func TestServiceCapabilitiesAnalyzerPersistedDefinition(t *testing.T) {
	// Recommendations read definitions from deployment snapshots; decoding normalizes them.
	var desired compose.Compose
	payload := []byte(`{"services":[{"name":"api","image":"api:1","cap_add":[" cap_sys_admin "]}]}`)
	require.NoError(t, json.Unmarshal(payload, &desired, jsonv1.DefaultOptionsV1()))
	analyzer := &ServiceCapabilitiesAnalyzer{now: time.Now}

	recommendations := analyzer.Analyze(context.Background(), recommendationTestStack(desired.Services...))

	require.Len(t, recommendations, 1)
	assert.Equal(t, domain.TypeServiceCapabilitiesPrivileged, recommendations[0].Type)
}
