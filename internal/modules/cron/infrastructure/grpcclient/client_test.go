package grpcclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	pb "github.com/swarm-deploy/cron-controller/pkg/grpc-api/croncontroller/v1"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"google.golang.org/grpc"
)

type stubCronServer struct {
	pb.UnimplementedCronControllerServiceServer
}

func (stubCronServer) ListJobs(context.Context, *pb.ListJobsRequest) (*pb.ListJobsResponse, error) {
	return &pb.ListJobsResponse{
		Jobs: []*pb.Job{{JobId: "job-1", StackName: "prod", ServiceName: "prod_backup"}},
	}, nil
}

func TestClientConnectsOverPlaintextWhenTLSOmitted(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	server := grpc.NewServer()
	pb.RegisterCronControllerServiceServer(server, stubCronServer{})
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	t.Cleanup(func() {
		server.Stop()
		_ = listener.Close()
		require.NoError(t, <-serveErr)
	})

	client, err := New(config.CronSpec{Endpoint: listener.Addr().String()})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })

	jobs, err := client.ListJobs(t.Context())
	require.NoError(t, err)
	require.Len(t, jobs.Jobs, 1)
	require.Equal(t, "job-1", jobs.Jobs[0].JobID)
}

func TestClientUsesExplicitTrustAndCreatesChannelWithoutDialing(t *testing.T) {
	cfg := config.CronSpec{Endpoint: "dns:///cron-controller.invalid:9443", TLS: cronTLSFiles(t)}
	tlsConfig, err := clientTLS(cfg.TLS)
	require.NoError(t, err)
	require.NotNil(t, tlsConfig.RootCAs)
	require.False(t, tlsConfig.InsecureSkipVerify)
	require.Equal(t, "cron-controller.test", tlsConfig.ServerName)
	require.GreaterOrEqual(t, tlsConfig.MinVersion, uint16(tls.VersionTLS12))
	require.Len(t, tlsConfig.Certificates, 1)

	client, err := New(cfg)
	require.NoError(t, err)
	require.NoError(t, client.Close())
}

func TestClientRejectsBadTLSConfiguration(t *testing.T) {
	for _, tt := range []struct {
		name, field string
		mutate      func(*config.CronTLSSpec)
	}{
		{"missing DNS identity", "serverName", func(cfg *config.CronTLSSpec) { cfg.ServerName = " " }},
		{"missing CA file", "caFile", func(cfg *config.CronTLSSpec) { cfg.CAFile += ".missing" }},
		{"malformed CA bundle", "caFile", func(cfg *config.CronTLSSpec) { cfg.CAFile = cfg.KeyFile }},
		{"missing client certificate", "certFile", func(cfg *config.CronTLSSpec) { cfg.CertFile += ".missing" }},
		{"missing key", "keyFile", func(cfg *config.CronTLSSpec) { cfg.KeyFile += ".missing" }},
		{"malformed key", "keyFile", func(cfg *config.CronTLSSpec) { cfg.KeyFile = cfg.CertFile }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.CronSpec{Endpoint: "dns:///cron-controller.invalid:9443", TLS: cronTLSFiles(t)}
			tt.mutate(&cfg.TLS)
			client, err := New(cfg)
			require.ErrorContains(t, err, "cron.tls."+tt.field)
			require.Nil(t, client)
		})
	}
}

func cronTLSFiles(t *testing.T) config.CronTLSSpec {
	t.Helper()
	caCert, caKey := cronTestCertificate(t, nil, nil, true)
	cert, key := cronTestCertificate(t, caCert, caKey, false)

	dir := t.TempDir()
	caFile, certFile, keyFile := filepath.Join(dir, "ca.pem"), filepath.Join(dir, "client.pem"), filepath.Join(dir, "client.key")
	keyBytes, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	for _, item := range []struct {
		path, kind string
		bytes      []byte
	}{
		{caFile, "CERTIFICATE", caCert.Raw}, {certFile, "CERTIFICATE", cert.Raw}, {keyFile, "PRIVATE KEY", keyBytes},
	} {
		require.NoError(t, os.WriteFile(item.path, pem.EncodeToMemory(&pem.Block{
			Type: item.kind, Bytes: item.bytes,
		}), 0o600))
	}
	return config.CronTLSSpec{ServerName: "cron-controller.test", CAFile: caFile, CertFile: certFile, KeyFile: keyFile}
}

func cronTestCertificate(
	t *testing.T, issuer *x509.Certificate, signer ed25519.PrivateKey, root bool,
) (*x509.Certificate, ed25519.PrivateKey) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(2), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		DNSNames: []string{"swarm-deploy.test"},
	}
	if root {
		template.SerialNumber = big.NewInt(1)
		template.KeyUsage = x509.KeyUsageCertSign
		template.ExtKeyUsage = nil
		template.IsCA, template.BasicConstraintsValid = true, true
		issuer, signer = template, key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, issuer, pub, signer)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return cert, key
}
