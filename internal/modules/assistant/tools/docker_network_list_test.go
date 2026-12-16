package tools

import (
	"context"
	"encoding/json/v2"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	resourcenetwork "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/network"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestDockerNetworkListExecute(t *testing.T) {
	ctrl := gomock.NewController(t)
	networkReader := resourcenetwork.NewMockRepository(ctrl)
	tool := NewDockerNetworkList(networkReader)

	networkReader.EXPECT().
		ReadAll(gomock.Any(), resourcenetwork.Filter{}).
		Return([]resourcenetwork.Info{
			{
				Name:       "backend",
				Scope:      "swarm",
				Driver:     "overlay",
				Internal:   true,
				Attachable: true,
				Ingress:    false,
				Managed:    true,
				Stack:      "app",
				Labels: map[string]string{
					"com.example.team": "platform",
				},
				IPAM: []resourcenetwork.IPAMConfig{{
					Subnet: "10.0.0.0/24", Gateway: "10.0.0.1",
					AuxAddresses: map[string]string{"router": "10.0.0.2"},
				}},
				Services: []resourcenetwork.ServiceEndpoint{{Name: "app_api", VIP: "10.0.0.10"}},
				Peers:    []resourcenetwork.Peer{{Name: "node-a", IP: "192.0.2.1"}},
			},
		}, nil)

	response, err := tool.Execute(context.Background(), routing.Request{})
	require.NoError(t, err, "execute docker_network_list")

	var payload struct {
		Networks []swarm.Network `json:"networks"`
	}

	encoded, err := json.Marshal(response.Payload)
	require.NoError(t, err, "encode response payload")
	require.NoError(t, json.Unmarshal(encoded, &payload), "decode response")
	require.Len(t, payload.Networks, 1, "expected one network")
	assert.Equal(t, "backend", payload.Networks[0].Name, "unexpected network name")
	assert.True(t, payload.Networks[0].Internal, "unexpected internal flag")
	assert.Equal(t, "app", payload.Networks[0].Stack, "stack contract changed")
	assert.Equal(t, "app", payload.Networks[0].Labels[labelsdict.StackNamespace], "stack label contract changed")
	assert.Equal(t, labelsdict.NetworkManagedValue,
		payload.Networks[0].Labels[labelsdict.NetworkManagedKey], "managed label contract changed")
	assert.Equal(t, "10.0.0.2", payload.Networks[0].IPAM[0].AuxAddress["router"], "IPAM contract changed")
	assert.Equal(t, "10.0.0.10", payload.Networks[0].Services["app_api"].VIP, "services contract changed")
	assert.Equal(t, "node-a", payload.Networks[0].Peers[0].Name, "peers contract changed")
}

func TestDockerNetworkListExecuteFailsOnInspectError(t *testing.T) {
	ctrl := gomock.NewController(t)
	networkReader := resourcenetwork.NewMockRepository(ctrl)
	tool := NewDockerNetworkList(networkReader)

	networkReader.EXPECT().
		ReadAll(gomock.Any(), resourcenetwork.Filter{}).
		Return(nil, errors.New("docker unavailable"))

	_, err := tool.Execute(context.Background(), routing.Request{})
	require.Error(t, err, "expected execute error")
	assert.Contains(t, err.Error(), "list networks", "unexpected error")
}
