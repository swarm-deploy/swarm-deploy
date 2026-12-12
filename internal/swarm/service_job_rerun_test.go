package swarm

import (
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServiceManagerRerunJob(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		mode          dockerswarm.ServiceMode
		inspectStatus int
		updateStatus  int
		want          error
		updates       int
	}{
		{name: "success", mode: dockerswarm.ServiceMode{ReplicatedJob: &dockerswarm.ReplicatedJob{}}, updates: 1},
		{name: "replicated service", mode: dockerswarm.ServiceMode{Replicated: &dockerswarm.ReplicatedService{}}, want: ErrServiceModeUnsupported},
		{name: "global service", mode: dockerswarm.ServiceMode{Global: &dockerswarm.GlobalService{}}, want: ErrServiceModeUnsupported},
		{name: "global job", mode: dockerswarm.ServiceMode{GlobalJob: &dockerswarm.GlobalJob{}}, want: ErrServiceModeUnsupported},
		{name: "missing", mode: dockerswarm.ServiceMode{ReplicatedJob: &dockerswarm.ReplicatedJob{}}, inspectStatus: http.StatusNotFound, want: ErrServiceNotFound},
		{name: "version conflict", mode: dockerswarm.ServiceMode{ReplicatedJob: &dockerswarm.ReplicatedJob{}}, updateStatus: http.StatusConflict, want: ErrServiceConflict, updates: 1},
		{name: "docker failure", mode: dockerswarm.ServiceMode{ReplicatedJob: &dockerswarm.ReplicatedJob{}}, updateStatus: http.StatusInternalServerError, updates: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			service := dockerswarm.Service{
				ID: "service-id",
				Meta: dockerswarm.Meta{Version: dockerswarm.Version{Index: 42}},
				Spec: dockerswarm.ServiceSpec{
					Annotations:  dockerswarm.Annotations{Name: "infra_report"},
					Mode:         tc.mode,
					TaskTemplate: dockerswarm.TaskSpec{ForceUpdate: 7},
				},
			}
			updates := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodGet {
					assert.Equal(t, "/v1.48/services/service-id", r.URL.Path)
					if tc.inspectStatus != 0 {
						w.WriteHeader(tc.inspectStatus)
						_, _ = w.Write([]byte(`{"message":"Docker detail"}`))
						return
					}
					require.NoError(t, json.MarshalWrite(w, service, jsonv1.DefaultOptionsV1()))
					return
				}
				require.Equal(t, http.MethodPost, r.Method)
				assert.Equal(t, "/v1.48/services/service-id/update", r.URL.Path)
				assert.Equal(t, "42", r.URL.Query().Get("version"))
				updates++
				if tc.updateStatus != 0 {
					w.WriteHeader(tc.updateStatus)
					_, _ = w.Write([]byte(`{"message":"Docker detail"}`))
					return
				}
				var spec dockerswarm.ServiceSpec
				require.NoError(t, json.UnmarshalRead(r.Body, &spec, jsonv1.DefaultOptionsV1()))
				assert.Equal(t, uint64(8), spec.TaskTemplate.ForceUpdate)
				_, _ = w.Write([]byte(`{}`))
			}))
			t.Cleanup(server.Close)

			manager := newServiceManager(newTestDockerClient(t, server))
			err := manager.RerunJob(t.Context(), NewServiceIDReference("service-id"))
			failed := tc.want != nil || tc.inspectStatus != 0 || tc.updateStatus != 0
			if failed {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			if tc.want != nil {
				assert.ErrorIs(t, err, tc.want)
			}
			assert.Equal(t, tc.updates, updates)
		})
	}
}
