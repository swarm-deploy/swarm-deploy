package converter

import (
	"os"
	"path/filepath"
	"testing"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/deployer/resources"
)

func TestServiceSecurityOptions(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "stack.yaml")
	raw := []byte(`services:
  app:
    image: alpine
    security_opt: [apparmor:unconfined, no-new-privileges, seccomp=policy.json]
    credential_spec: {file: example.json}
  peer:
    image: alpine
  empty:
    image: alpine
    security_opt: []
`)
	require.NoError(t, os.WriteFile(manifest, raw, 0o600))
	policy := []byte(`{"defaultAction":"SCMP_ACT_ERRNO","syscalls":[]}`)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "policy.json"), policy, 0o600))
	file, err := compose.NewFileLoader().Load(t.Context(), manifest)
	require.NoError(t, err)
	networks := []NetworkSpec{{Alias: "default", ID: "net"}}
	spec, err := convertService("demo", file.Compose.Services[0], nil, networks, resources.Resolved{})
	require.NoError(t, err)
	assert.Equal(t, &dockerswarm.Privileges{
		NoNewPrivileges: true,
		CredentialSpec:  &dockerswarm.CredentialSpec{File: "example.json"},
		AppArmor:        &dockerswarm.AppArmorOpts{Mode: dockerswarm.AppArmorModeDisabled},
		Seccomp:         &dockerswarm.SeccompOpts{Mode: dockerswarm.SeccompModeCustom, Profile: policy},
	}, spec.TaskTemplate.ContainerSpec.Privileges)
	for _, service := range file.Compose.Services[1:] {
		peer, err := convertService("demo", service, nil, networks, resources.Resolved{})
		require.NoError(t, err)
		assert.Nil(t, peer.TaskTemplate.ContainerSpec.Privileges, service.Name)
	}
	unresolved := parseStack(t, string(raw))
	_, err = convertService("demo", unresolved.Services[0], nil, networks, resources.Resolved{})
	require.ErrorContains(t, err, "seccomp profile not loaded")
}
