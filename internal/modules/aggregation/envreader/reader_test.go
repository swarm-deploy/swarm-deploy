package envreader

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	clusterdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestReadServiceEnvironment(t *testing.T) {
	t.Parallel()
	status := swarm.ServiceStatus{ContainerEnv: []string{"HOST={{.Node.Hostname}}", "PASSWORD=left=right", "EMPTY="}}
	assert.Equal(t, []Variable{
		{Name: "HOST", Value: "{{.Node.Hostname}}"},
		{Name: "PASSWORD", Value: "left=right", Sensitive: true},
		{Name: "EMPTY"},
	}, Read(status.ContainerEnv))
}

func TestReadTaskSkipsSnapshotsForLiterals(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	task := swarm.ServiceTaskDetails{ServiceID: "svc", NodeID: "n", Environment: []string{"KEY=left=right"}}
	got := ReadTask(t.Context(), task, NewMockServiceReader(ctrl), NewMockNodeReader(ctrl))
	assert.Equal(t, []Variable{{Name: "KEY", Value: "left=right"}}, got)
}

func TestReadTaskSnapshots(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		task       swarm.ServiceTaskDetails
		serviceErr error
		nodeErr    error
		want       []string
	}{
		{
			name: "global task shares snapshots across templates",
			task: swarm.ServiceTaskDetails{ID: "t", ServiceID: "svc", NodeID: "n"},
			want: []string{"infra_agent.n.t", "n", "worker", "infra_agent-n", "svc"},
		},
		{
			name:       "service lookup failure preserves the node and task",
			task:       swarm.ServiceTaskDetails{ID: "t", ServiceID: "svc", NodeID: "n", Slot: 1},
			serviceErr: errors.New("service unavailable"),
			want:       []string{".1.t", "1", "worker", "-1", "svc"},
		},
		{
			name:    "node lookup failure preserves the service and task",
			task:    swarm.ServiceTaskDetails{ID: "t", ServiceID: "svc", NodeID: "n", Slot: 1},
			nodeErr: errors.New("node unavailable"),
			want:    []string{"infra_agent.1.t", "1", "", "infra_agent-1", "svc"},
		},
		{
			name: "pending task with explicit name and no snapshot IDs",
			task: swarm.ServiceTaskDetails{ID: "t", Name: "explicit"},
			want: []string{"explicit", "", "", "-", ""},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			services, nodes := NewMockServiceReader(ctrl), NewMockNodeReader(ctrl)
			if tc.task.ServiceID != "" {
				services.EXPECT().Find(gomock.Any(), servicedomain.FindFilter{DockerID: "svc"}).
					Return(&servicedomain.Info{FullName: "infra_agent"}, tc.serviceErr)
			}
			if tc.task.NodeID != "" {
				nodes.EXPECT().ReadByID(gomock.Any(), "n").
					Return(clusterdomain.Node{Hostname: "worker"}, tc.nodeErr == nil, tc.nodeErr)
			}
			tc.task.Environment = []string{
				"NAME={{.Task.Name}}", "SLOT={{.Task.Slot}}", "HOST={{.Node.Hostname}}",
				"SVC={{.Service.Name}}-{{.Task.Slot}}", "ID={{.Service.ID}}",
			}
			got := ReadTask(t.Context(), tc.task, services, nodes)
			require.Len(t, got, len(tc.want))
			for i, want := range tc.want {
				require.NotNil(t, got[i].ResolvedValue)
				assert.Equal(t, want, *got[i].ResolvedValue, got[i].Name)
			}
		})
	}
}
