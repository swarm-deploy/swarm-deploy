package config

import (
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
)

// IntegrationsSpec contains optional external read services.
type IntegrationsSpec struct {
	// TraceExplorer configures distributed trace reads separately from OTLP export.
	TraceExplorer TraceExplorerSpec `yaml:"traceExplorer"`
}

// TraceExplorerSpec configures a trusted internal gRPC service.
type TraceExplorerSpec struct {
	// Endpoint is host:port. Empty disables trace reads.
	Endpoint string `yaml:"endpoint"`
}

var traceHostLabel = regexp.MustCompile(`^[a-zA-Z0-9_](?:[a-zA-Z0-9_-]{0,61}[a-zA-Z0-9_])?$`)

func (s *TraceExplorerSpec) normalizeAndValidate() error {
	s.Endpoint = strings.TrimSpace(s.Endpoint)
	if s.Endpoint == "" {
		return nil
	}
	host, port, err := net.SplitHostPort(s.Endpoint)
	n, portErr := strconv.ParseUint(port, 10, 16)
	invalid := errors.New("integrations.traceExplorer.endpoint must be a host and numeric port (host:port)")
	if err != nil || portErr != nil || n == 0 {
		return invalid
	}
	if net.ParseIP(host) != nil {
		return nil
	}
	const maxHostLength = 253
	if len(host) > maxHostLength || strings.HasPrefix(s.Endpoint, "[") {
		return invalid
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if !traceHostLabel.MatchString(label) {
			return invalid
		}
	}
	return nil
}
