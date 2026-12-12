package tools

import (
	"context"
	"fmt"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
	resourcenetwork "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/network"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/labelsdict"
)

// DockerNetworkList returns current Docker networks snapshot.
type DockerNetworkList struct {
	reader resourcenetwork.Repository
}

// NewDockerNetworkList creates docker_network_list component.
func NewDockerNetworkList(networkReader resourcenetwork.Repository) *DockerNetworkList {
	return &DockerNetworkList{
		reader: networkReader,
	}
}

// Definition returns tool metadata visible to the model.
func (l *DockerNetworkList) Definition() routing.ToolDefinition {
	return routing.ToolDefinition{
		Name:        config.AssistantToolNameDockerNetworkList,
		Category:    "cluster",
		Description: "Returns current Docker networks snapshot.",
		ParametersJSONSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Request: struct{}{},
	}
}

// Execute runs docker_network_list tool.
func (l *DockerNetworkList) Execute(ctx context.Context, _ routing.Request) (routing.Response, error) {
	networks, err := l.reader.ReadAll(ctx, resourcenetwork.Filter{})
	if err != nil {
		return routing.Response{}, fmt.Errorf("list networks: %w", err)
	}

	payload := struct {
		Networks []dockerNetwork `json:"networks"`
	}{
		Networks: toDockerNetworks(networks),
	}

	return routing.Response{
		Payload: payload,
	}, nil
}

// dockerNetwork preserves the existing assistant tool JSON contract while the source is provider-neutral.
type dockerNetwork struct {
	ID         string                              `json:"id"`
	Name       string                              `json:"name"`
	CreatedAt  time.Time                           `json:"created_at,omitempty"`
	Scope      string                              `json:"scope"`
	Driver     string                              `json:"driver"`
	EnableIPv4 bool                                `json:"enable_ipv4"`
	EnableIPv6 bool                                `json:"enable_ipv6"`
	Internal   bool                                `json:"internal"`
	Attachable bool                                `json:"attachable"`
	Ingress    bool                                `json:"ingress"`
	Labels     map[string]string                   `json:"labels"`
	Options    map[string]string                   `json:"options"`
	ConfigOnly bool                                `json:"config_only"`
	ConfigFrom string                              `json:"config_from,omitempty"`
	IPAMDriver string                              `json:"ipam_driver,omitempty"`
	IPAM       []dockerNetworkIPAMConfig           `json:"ipam,omitempty"`
	Services   map[string]dockerNetworkServiceInfo `json:"services,omitempty"`
	Peers      []dockerNetworkPeerInfo             `json:"peers,omitempty"`
	Stack      string                              `json:"stack,omitempty"`
}

type dockerNetworkIPAMConfig struct {
	Subnet     string            `json:",omitempty"`
	IPRange    string            `json:",omitempty"`
	Gateway    string            `json:",omitempty"`
	AuxAddress map[string]string `json:"AuxiliaryAddresses,omitempty"`
}

type dockerNetworkServiceInfo struct {
	VIP          string
	Ports        []string
	LocalLBIndex int
	Tasks        []dockerNetworkTask
}

type dockerNetworkTask struct {
	Name       string
	EndpointID string
	EndpointIP string
	Info       map[string]string
}

type dockerNetworkPeerInfo struct {
	Name string
	IP   string
}

func toDockerNetworks(source []resourcenetwork.Info) []dockerNetwork {
	result := make([]dockerNetwork, 0, len(source))
	for _, item := range source {
		labels := cloneToolStringMap(item.Labels)
		if item.Stack != "" {
			if labels == nil {
				labels = map[string]string{}
			}
			labels[labelsdict.StackNamespace] = item.Stack
		}
		if item.Managed {
			if labels == nil {
				labels = map[string]string{}
			}
			labels[labelsdict.NetworkManagedKey] = labelsdict.NetworkManagedValue
		}
		mapped := dockerNetwork{
			ID: item.ID, Name: item.Name, CreatedAt: item.CreatedAt, Scope: item.Scope, Driver: item.Driver,
			EnableIPv4: item.EnableIPv4, EnableIPv6: item.EnableIPv6, Internal: item.Internal,
			Attachable: item.Attachable, Ingress: item.Ingress, Labels: labels,
			Options: cloneToolStringMap(item.Options), ConfigOnly: item.ConfigOnly, ConfigFrom: item.ConfigFrom,
			IPAMDriver: item.IPAMDriver, Stack: item.Stack,
		}
		for _, pool := range item.IPAM {
			mapped.IPAM = append(mapped.IPAM, dockerNetworkIPAMConfig{
				Subnet: pool.Subnet, IPRange: pool.IPRange, Gateway: pool.Gateway,
				AuxAddress: cloneToolStringMap(pool.AuxAddresses),
			})
		}
		if len(item.Services) > 0 {
			mapped.Services = make(map[string]dockerNetworkServiceInfo, len(item.Services))
			for _, service := range item.Services {
				mapped.Services[service.Name] = dockerNetworkServiceInfo{VIP: service.VIP}
			}
		}
		for _, peer := range item.Peers {
			mapped.Peers = append(mapped.Peers, dockerNetworkPeerInfo{Name: peer.Name, IP: peer.IP})
		}
		result = append(result, mapped)
	}
	return result
}

func cloneToolStringMap(source map[string]string) map[string]string {
	if source == nil {
		return nil
	}
	result := make(map[string]string, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}
