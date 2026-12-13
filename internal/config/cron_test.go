package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCronConfiguration(t *testing.T) {
	tls := CronTLSSpec{ServerName: "cron", CAFile: "/ca", CertFile: "/crt", KeyFile: "/key"}

	t.Run("trim configured values", func(t *testing.T) {
		cfg := CronSpec{Endpoint: " cron:443 ", TLS: CronTLSSpec{" cron ", " /ca ", " /crt ", " /key "}}
		require.NoError(t, cfg.normalizeAndValidate())
		require.Equal(t, CronSpec{Endpoint: "cron:443", TLS: tls}, cfg)
	})
	t.Run("disabled", func(t *testing.T) {
		cfg := CronSpec{Endpoint: "  ", TLS: CronTLSSpec{CAFile: "  "}}
		require.NoError(t, cfg.normalizeAndValidate())
		require.Empty(t, cfg)
	})
	t.Run("plaintext without tls", func(t *testing.T) {
		cfg := CronSpec{Endpoint: " cron:9443 "}
		require.NoError(t, cfg.normalizeAndValidate())
		require.Equal(t, CronSpec{Endpoint: "cron:9443"}, cfg)
		require.False(t, cfg.TLS.Enabled())
	})
	for _, field := range []struct {
		name string
		set  func(*CronTLSSpec, string)
	}{
		{"serverName", func(c *CronTLSSpec, v string) { c.ServerName = v }},
		{"caFile", func(c *CronTLSSpec, v string) { c.CAFile = v }},
		{"certFile", func(c *CronTLSSpec, v string) { c.CertFile = v }},
		{"keyFile", func(c *CronTLSSpec, v string) { c.KeyFile = v }},
	} {
		t.Run(field.name, func(t *testing.T) {
			cfg := CronSpec{Endpoint: "cron:443", TLS: tls}
			field.set(&cfg.TLS, " ")
			require.ErrorContains(t, cfg.normalizeAndValidate(), "cron.tls."+field.name+" is required")
			cfg = CronSpec{Endpoint: " "}
			field.set(&cfg.TLS, "/configured")
			require.EqualError(t, cfg.normalizeAndValidate(), "cron.tls."+field.name+" requires cron.endpoint")
		})
	}
}
