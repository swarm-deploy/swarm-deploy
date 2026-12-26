package swarm

import (
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/docker/docker/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServiceSecurityAPIVersion(t *testing.T) {
	nnp := &dockerswarm.Privileges{NoNewPrivileges: true}
	for _, tc := range []struct {
		name, version string
		pinned        bool
		privileges    *dockerswarm.Privileges
		reject        bool
	}{
		{name: "negotiated", version: "1.43", privileges: nnp, reject: true},
		{name: "pinned", version: "1.43", pinned: true, privileges: nnp, reject: true},
		{name: "seccomp only", version: "1.43", reject: true, privileges: &dockerswarm.Privileges{
			Seccomp: &dockerswarm.SeccompOpts{Mode: dockerswarm.SeccompModeCustom, Profile: []byte(`{"defaultAction":"SCMP_ACT_ERRNO"}`)},
		}},
		{name: "apparmor only", version: "1.43", reject: true, privileges: &dockerswarm.Privileges{
			AppArmor: &dockerswarm.AppArmorOpts{Mode: dockerswarm.AppArmorModeDisabled},
		}},
		{name: "minimum supported", version: "1.44", privileges: nnp},
		{name: "credential spec only", version: "1.43", privileges: &dockerswarm.Privileges{
			CredentialSpec: &dockerswarm.CredentialSpec{File: "example.json"},
		}},
		{name: "defaults", version: "1.43"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := dockerswarm.ServiceSpec{
				Annotations:  dockerswarm.Annotations{Name: "demo_app"},
				Mode:         dockerswarm.ServiceMode{Replicated: &dockerswarm.ReplicatedService{Replicas: new(uint64(1))}},
				TaskTemplate: dockerswarm.TaskSpec{ContainerSpec: &dockerswarm.ContainerSpec{Image: "alpine", Privileges: tc.privileges}},
			}
			var writes atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.URL.Path == "/_ping":
					w.Header().Set("API-Version", tc.version)
					if tc.pinned {
						w.Header().Set("API-Version", "1.51")
					}
				case r.Method == http.MethodGet:
					assert.NoError(t, json.MarshalWrite(w, dockerswarm.Service{ID: "id", Spec: spec}, jsonv1.DefaultOptionsV1()))
				case r.Method == http.MethodPost:
					writes.Add(1)
					_, _ = w.Write([]byte(`{"ID":"id"}`))
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
			}))
			t.Cleanup(server.Close)
			opts := []client.Opt{client.WithHost(server.URL), client.WithHTTPClient(server.Client()), client.WithAPIVersionNegotiation()}
			if tc.pinned {
				opts = append(opts, client.WithVersion(tc.version))
			}
			docker, err := client.NewClientWithOpts(opts...)
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, docker.Close()) })
			manager := newServiceManager(docker)
			_, createErr := manager.Create(t.Context(), spec, dockerswarm.ServiceCreateOptions{})
			updateErr := manager.Update(t.Context(), "id", dockerswarm.Version{Index: 1}, spec, dockerswarm.ServiceUpdateOptions{})
			_, scaleErr := manager.ScaleByID(t.Context(), "id", 2)
			if tc.reject {
				assert.Zero(t, writes.Load(), "unsupported settings must never reach a service write")
				for _, err := range []error{createErr, updateErr, scaleErr} {
					assert.ErrorContains(t, err, "security_opt")
					assert.ErrorContains(t, err, "1.44")
				}
				assert.True(t, ServiceUpdateRejected(updateErr))
				return
			}
			require.NoError(t, createErr)
			require.NoError(t, updateErr)
			require.NoError(t, scaleErr)
			assert.Equal(t, int32(3), writes.Load())
		})
	}
}
