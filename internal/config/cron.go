package config

import (
	"errors"
	"fmt"
	"strings"
)

// CronSpec configures access to the optional Cron Controller gRPC API.
type CronSpec struct {
	// Endpoint is the gRPC target. Empty disables the integration.
	Endpoint string `yaml:"endpoint"`
	// TLS contains the controller trust and client identity settings.
	TLS CronTLSSpec `yaml:"tls"`
}

// CronTLSSpec identifies the mounted certificates for mutual TLS.
type CronTLSSpec struct {
	// ServerName is the controller's expected TLS server name.
	ServerName string `yaml:"serverName"`
	// CAFile is the path to the controller's trusted CA bundle.
	CAFile string `yaml:"caFile"`
	// CertFile is the path to the client certificate chain.
	CertFile string `yaml:"certFile"`
	// KeyFile is the path to the client private key.
	KeyFile string `yaml:"keyFile"`
}

func (c *CronSpec) normalizeAndValidate() error {
	c.Endpoint = strings.TrimSpace(c.Endpoint)
	fields := []struct {
		name  string
		value *string
	}{
		{"serverName", &c.TLS.ServerName},
		{"caFile", &c.TLS.CAFile},
		{"certFile", &c.TLS.CertFile},
		{"keyFile", &c.TLS.KeyFile},
	}

	var errs []error
	for _, field := range fields {
		*field.value = strings.TrimSpace(*field.value)
		switch {
		case c.Endpoint != "" && *field.value == "":
			errs = append(errs, fmt.Errorf("cron.tls.%s is required when cron.endpoint is configured", field.name))
		case c.Endpoint == "" && *field.value != "":
			errs = append(errs, fmt.Errorf("cron.tls.%s requires cron.endpoint", field.name))
		}
	}
	return errors.Join(errs...)
}
