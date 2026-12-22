package config

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"github.com/artarts36/specw"
	"go.yaml.in/yaml/v3"
)

type WebSpec struct {
	// Address is an HTTP listen address for UI and API server.
	Address string `yaml:"address"`
	// Origin is the optional public HTTP origin used to build links to the web interface.
	Origin string `yaml:"origin"`
	// BasePath is the URL path prefix for UI and API routes.
	BasePath string `yaml:"basePath"`
	// PWA contains installed web application settings.
	PWA WebPWASpec `yaml:"pwa"`
	// Security contains UI and API access settings.
	Security SecuritySpec `yaml:"security"`
	// UI contains settings exposed to the web UI.
	UI WebUISpec `yaml:"ui"`
}

type WebPWASpec struct {
	// Name is the full installed web application name.
	Name string `yaml:"name"`
	// ShortName is the installed web application name used when space is limited.
	ShortName string `yaml:"shortName"`
}

type WebUISpec struct {
	// LogViewer contains settings for the task log viewer.
	LogViewer LogViewerSpec `yaml:"logViewer"`
}

type LogViewerSpec struct {
	// LinkFields maps log field names to URL templates.
	LinkFields map[string]string `yaml:"linkFields"`
}

type SecuritySpec struct {
	// Authentication contains web authentication strategy settings.
	Authentication AuthenticationSpec `yaml:"authentication"`
}

type AuthenticationSpec struct {
	// Basic contains HTTP Basic authentication settings.
	Basic BasicAuthenticationSpec `yaml:"basic"`
	// AuthProxy contains authentication settings for a trusted reverse proxy.
	AuthProxy AuthProxyAuthenticationSpec `yaml:"authProxy"`
}

type BasicAuthenticationSpec struct {
	// HTPasswdFile is a path to htpasswd file with user credentials.
	HTPasswdFile specw.File `yaml:"htpasswdFile"`
}

type AuthProxyAuthenticationSpec struct {
	// LoginHeader is the request header containing the authenticated user login.
	LoginHeader string `yaml:"loginHeader"`
	// TrustedProxies limits which direct peers may supply the login header. Empty allows any peer.
	TrustedProxies TrustedProxies `yaml:"trustedProxies"`
}

// TrustedProxies holds the parsed IP addresses and CIDR ranges of authentication proxies.
type TrustedProxies []netip.Prefix

// UnmarshalYAML converts individual addresses to single-host prefixes at startup.
func (proxies *TrustedProxies) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.SequenceNode {
		return errors.New("web.security.authentication.authProxy.trustedProxies must be a list of IP addresses or CIDRs")
	}

	prefixes := make(TrustedProxies, 0, len(node.Content))
	for i, item := range node.Content {
		value := strings.TrimSpace(item.Value)
		if addr, err := netip.ParseAddr(value); err == nil && addr.Zone() == "" {
			addr = addr.Unmap()
			prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}

		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return fmt.Errorf("web.security.authentication.authProxy.trustedProxies[%d]: invalid IP or CIDR %q", i, value)
		}
		// Match IPv4-mapped networks against the same unmapped addresses as individual hosts.
		const mappedBits = 96
		if prefix.Addr().Is4In6() && prefix.Bits() >= mappedBits {
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-mappedBits)
		}
		prefixes = append(prefixes, prefix)
	}
	*proxies = prefixes
	return nil
}
