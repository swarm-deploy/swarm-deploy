package enrichment

import (
	"testing"

	"github.com/stretchr/testify/assert"
	serviceType "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/stype"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
)

func TestMetadataExtractorResolveTypePriority(t *testing.T) {
	resolver := NewExtractor()

	cases := []struct {
		name     string
		image    string
		labels   Labels
		expected serviceType.Type
	}{
		{
			name:  "service label has top priority",
			image: "docker.io/library/postgres:16",
			labels: Labels{
				Service: map[string]string{
					labelsdict.ServiceType: "monitoring",
				},
				Container: map[string]string{
					labelsdict.ServiceType: "database",
				},
			},
			expected: serviceType.Monitoring,
		},
		{
			name:  "container label used when service label is invalid",
			image: "docker.io/library/postgres:16",
			labels: Labels{
				Service: map[string]string{
					labelsdict.ServiceType: "invalid",
				},
				Container: map[string]string{
					labelsdict.ServiceType: "delivery",
				},
			},
			expected: serviceType.Delivery,
		},
		{
			name:     "dictionary value used from image name",
			image:    "registry.example.com/team/postgres:16",
			labels:   Labels{},
			expected: serviceType.Database,
		},
		{
			name:     "reverse proxy dictionary value used from image name",
			image:    "docker.io/library/traefik:3.0",
			labels:   Labels{},
			expected: serviceType.ReverseProxy,
		},
		{
			name:     "cron manager dictionary value used from image name",
			image:    "crazymax/swarm-cronjob:latest",
			labels:   Labels{},
			expected: serviceType.CronManager,
		},
		{
			name:     "postgres MCP dictionary value used from image name",
			image:    "registry.example.com/team/postgres-mcp:latest",
			labels:   Labels{},
			expected: serviceType.MCP,
		},
		{
			name:     "NATS MCP dictionary value used from image name",
			image:    "registry.example.com/team/mcp-nats:v1.0.0",
			labels:   Labels{},
			expected: serviceType.MCP,
		},
		{
			name:  "normalizes MCP service type label",
			image: "registry.example.com/team/custom-mcp:1",
			labels: Labels{
				Service: map[string]string{
					labelsdict.ServiceType: "MCP",
				},
			},
			expected: serviceType.MCP,
		},
		{
			name:  "normalizes camel case service type labels",
			image: "registry.example.com/team/custom-worker:1",
			labels: Labels{
				Service: map[string]string{
					labelsdict.ServiceType: "cronManager",
				},
			},
			expected: serviceType.CronManager,
		},
		{
			name:     "defaults to application when no strategy matches",
			image:    "registry.example.com/team/custom-worker:1",
			labels:   Labels{},
			expected: serviceType.Application,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			metadata := resolver.Extract(tc.image, tc.labels)
			assert.Equal(t, tc.expected, metadata.Type, "unexpected type")
		})
	}
}
