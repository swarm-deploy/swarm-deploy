// Package cron assembles the optional Cron Controller integration.
package cron

import (
	"fmt"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cron/infrastructure/grpcclient"
)

// Module supplies the Cron operation and read ports and owns the connection.
type Module struct {
	// Enabled indicates whether an endpoint is configured.
	Enabled bool
	// Client is the HTTP operation port, nil when disabled.
	Client domain.Client
	// Reader is the read-only port, nil when disabled.
	Reader domain.Reader
	// Launcher is the assistant launch and read port, nil when disabled.
	Launcher domain.Launcher
	client   *grpcclient.Client
}

// InitModule validates optional TLS material and creates a lazy gRPC connection when enabled.
func InitModule(cfg config.CronSpec) (*Module, error) {
	cfg.Endpoint = strings.TrimSpace(cfg.Endpoint)
	if cfg.Endpoint == "" {
		return &Module{}, nil
	}

	client, err := grpcclient.New(cfg)
	if err != nil {
		return nil, fmt.Errorf("initialize cron controller: %w", err)
	}
	return &Module{Enabled: true, Client: client, Reader: client, Launcher: client, client: client}, nil
}

// Close releases the configured controller connection.
func (m *Module) Close() error {
	if m.client == nil {
		return nil
	}
	return m.client.Close()
}
