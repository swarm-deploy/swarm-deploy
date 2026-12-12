package handlers

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	resourcenetwork "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/network"
	"go.uber.org/mock/gomock"
)

func TestHandlerListNetworks(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	networksReader := resourcenetwork.NewMockRepository(ctrl)
	h := &handler{
		networks: networksReader,
	}

	networksReader.EXPECT().
		ReadAll(gomock.Any(), resourcenetwork.Filter{Stacks: []string{"app", "infra"}}).
		Return([]resourcenetwork.Info{
			{
				ID:         "net-1",
				Name:       "shared-backend",
				Scope:      "swarm",
				Driver:     "overlay",
				Attachable: true,
				Managed:    true,
				Labels:     map[string]string{},
				Options: map[string]string{
					"encrypted": "true",
				},
			},
		}, nil)

	resp, err := h.ListNetworks(context.Background(), generated.ListNetworksParams{
		Stack: []string{"app", "infra"},
	})
	require.NoError(t, err, "list networks")
	require.NotNil(t, resp, "response must be set")
	require.Len(t, resp.Networks, 1, "expected one network")
	assert.Equal(t, "shared-backend", resp.Networks[0].Name, "unexpected network name")
	require.True(t, resp.Networks[0].Labels.IsSet(), "labels must be set")
	assert.True(t, resp.Networks[0].Managed, "network must be managed")
}

func TestHandlerListNetworksReturnsReaderError(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	networksReader := resourcenetwork.NewMockRepository(ctrl)
	h := &handler{
		networks: networksReader,
	}

	networksReader.EXPECT().
		ReadAll(gomock.Any(), resourcenetwork.Filter{}).
		Return(nil, errors.New("unreachable"))

	_, err := h.ListNetworks(context.Background(), generated.ListNetworksParams{})
	require.Error(t, err, "expected error")
	assert.Contains(t, err.Error(), "list docker networks", "unexpected error")
}
