// Package network owns the persisted observed Docker network catalog.
package network

import "time"

// Info is a provider-neutral observed network snapshot.
type Info struct {
	// ID is the provider network identifier.
	ID string `json:"id"`
	// Name is the provider network name.
	Name string `json:"name"`
	// Stack is the stack name derived from provider metadata.
	Stack string `json:"stack,omitempty"`
	// Scope describes where the network exists.
	Scope string `json:"scope"`
	// Driver is the network driver name.
	Driver string `json:"driver"`
	// CreatedAt is the network creation timestamp.
	CreatedAt time.Time `json:"created_at,omitempty"`
	// Internal indicates that the network is internal-only.
	Internal bool `json:"internal"`
	// Attachable indicates that standalone containers can attach to the network.
	Attachable bool `json:"attachable"`
	// Ingress indicates a routing-mesh ingress network.
	Ingress bool `json:"ingress"`
	// Managed indicates that swarm-deploy manages the network.
	Managed bool `json:"managed"`
	// EnableIPv4 indicates IPv4 support.
	EnableIPv4 bool `json:"enable_ipv4"`
	// EnableIPv6 indicates IPv6 support.
	EnableIPv6 bool `json:"enable_ipv6"`
	// ConfigOnly indicates a reusable configuration-only network.
	ConfigOnly bool `json:"config_only"`
	// ConfigFrom identifies the configuration-only source network.
	ConfigFrom string `json:"config_from,omitempty"`
	// IPAMDriver is the IP address management driver name.
	IPAMDriver string `json:"ipam_driver,omitempty"`
	// Labels contains public provider labels without swarm-deploy system labels.
	Labels map[string]string `json:"labels"`
	// Options contains driver-specific network options.
	Options map[string]string `json:"options"`
	// IPAM describes network address pools.
	IPAM []IPAMConfig `json:"ipam,omitempty"`
	// Services contains service endpoints reported by the network provider.
	Services []ServiceEndpoint `json:"services,omitempty"`
	// Peers contains network peers reported by the network provider.
	Peers []Peer `json:"peers,omitempty"`
}

// IPAMConfig describes one network address pool.
type IPAMConfig struct {
	// Subnet is the pool subnet.
	Subnet string `json:"subnet,omitempty"`
	// Gateway is the pool gateway.
	Gateway string `json:"gateway,omitempty"`
	// IPRange limits addresses allocated from the subnet.
	IPRange string `json:"ip_range,omitempty"`
	// AuxAddresses contains reserved named addresses.
	AuxAddresses map[string]string `json:"aux_addresses,omitempty"`
}

// ServiceEndpoint describes a service attached to a network.
type ServiceEndpoint struct {
	// Name is the provider service name.
	Name string `json:"name"`
	// VIP is the service virtual IP address.
	VIP string `json:"vip,omitempty"`
}

// Peer describes an overlay network peer.
type Peer struct {
	// Name is the peer name.
	Name string `json:"name"`
	// IP is the peer address.
	IP string `json:"ip"`
}
