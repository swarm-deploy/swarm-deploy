package network

import (
	"reflect"
	"strings"
	"testing"
	"time"

	dockernetwork "github.com/docker/docker/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
)

func TestMapNetworkInfoMapsAndClonesAllFields(t *testing.T) {
	createdAt := time.Date(2026, 12, 3, 10, 11, 12, 0, time.UTC)
	source := swarm.Network{
		ID: "network-id", Name: "app_backend", CreatedAt: createdAt, Scope: "swarm", Driver: "overlay",
		EnableIPv4: true, EnableIPv6: true, Internal: true, Attachable: true, Ingress: true,
		Labels: map[string]string{
			labelsdict.StackNamespace: "app", labelsdict.NetworkManagedKey: "TRUE", "owner": "platform",
		},
		Options: map[string]string{"encrypted": ""}, ConfigOnly: true, ConfigFrom: "config",
		IPAMDriver: "default",
		IPAM: []dockernetwork.IPAMConfig{{
			Subnet: "10.0.0.0/24", Gateway: "10.0.0.1", IPRange: "10.0.0.0/25",
			AuxAddress: map[string]string{"router": "10.0.0.2"},
		}},
		Services: map[string]dockernetwork.ServiceInfo{
			"app_worker": {VIP: "10.0.0.11"},
			"app_api":    {VIP: "10.0.0.10"},
		},
		Peers: []dockernetwork.PeerInfo{{Name: "node-b", IP: "192.0.2.2"}, {Name: "node-a", IP: "192.0.2.1"}},
	}

	got := mapNetworkInfo(source)
	assert.Equal(t, Info{
		ID: "network-id", Name: "app_backend", Stack: "app", Scope: "swarm", Driver: "overlay",
		CreatedAt: createdAt, EnableIPv4: true, EnableIPv6: true, Internal: true, Attachable: true,
		Ingress: true, Managed: true, ConfigOnly: true, ConfigFrom: "config", IPAMDriver: "default",
		Labels: map[string]string{"owner": "platform"}, Options: map[string]string{"encrypted": ""},
		IPAM: []IPAMConfig{{
			Subnet: "10.0.0.0/24", Gateway: "10.0.0.1", IPRange: "10.0.0.0/25",
			AuxAddresses: map[string]string{"router": "10.0.0.2"},
		}},
		Services: []ServiceEndpoint{{Name: "app_api", VIP: "10.0.0.10"}, {Name: "app_worker", VIP: "10.0.0.11"}},
		Peers:    []Peer{{Name: "node-a", IP: "192.0.2.1"}, {Name: "node-b", IP: "192.0.2.2"}},
	}, got)
	assert.NotContains(t, got.Labels, labelsdict.StackNamespace)
	assert.NotContains(t, got.Labels, labelsdict.NetworkManagedKey)

	source.Labels["owner"] = "changed"
	source.Options["encrypted"] = "changed"
	source.IPAM[0].AuxAddress["router"] = "changed"
	source.IPAM[0].Subnet = "changed"
	source.Peers[0].Name = "changed"
	assert.Equal(t, "platform", got.Labels["owner"])
	assert.Equal(t, "", got.Options["encrypted"])
	assert.Equal(t, "10.0.0.2", got.IPAM[0].AuxAddresses["router"])
	assert.Equal(t, "10.0.0.0/24", got.IPAM[0].Subnet)
	assert.Equal(t, "node-a", got.Peers[0].Name)
}

func TestInfoDoesNotContainDockerSDKTypes(t *testing.T) {
	require.False(t, containsDockerType(reflect.TypeFor[Info](), map[reflect.Type]bool{}))
}

func containsDockerType(current reflect.Type, visited map[reflect.Type]bool) bool {
	for current.Kind() == reflect.Pointer || current.Kind() == reflect.Slice || current.Kind() == reflect.Array || current.Kind() == reflect.Map {
		if strings.Contains(current.PkgPath(), "github.com/docker/docker") {
			return true
		}
		if current.Kind() == reflect.Map {
			if containsDockerType(current.Key(), visited) {
				return true
			}
		}
		current = current.Elem()
	}
	if strings.Contains(current.PkgPath(), "github.com/docker/docker") || visited[current] {
		return strings.Contains(current.PkgPath(), "github.com/docker/docker")
	}
	visited[current] = true
	if current.Kind() != reflect.Struct {
		return false
	}
	for index := range current.NumField() {
		if containsDockerType(current.Field(index).Type, visited) {
			return true
		}
	}
	return false
}
