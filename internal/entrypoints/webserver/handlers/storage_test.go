package handlers

import (
	"context"
	"encoding/json/v2"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain/journalmock"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	"go.uber.org/mock/gomock"
)

func TestStorageResponses(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := journalmock.NewMockStorageReader(ctrl)
	services := swarm.NewMockServiceManager(ctrl)
	nodes := swarm.NewMockNodeManager(ctrl)
	h := &handler{storageProfiles: usecase.NewStorage(reader, nodes, services)}
	at := time.Date(2026, 12, 27, 6, 0, 0, 0, time.UTC)
	state := &domain.SnapshotState{CollectedAt: at}
	reader.EXPECT().GetClusterStorageOverview(gomock.Any()).Return(domain.ClusterStorageOverview{
		Nodes: []domain.NodeStorageBrief{{NodeID: "a", FilesystemsState: state, CapacityIncomplete: true}},
	}, nil)
	nodes.EXPECT().List(gomock.Any()).Return([]swarm.Node{{ID: "a"}, {ID: "b", Hostname: "new"}}, nil)
	reader.EXPECT().GetNodeStorageDetail(gomock.Any(), "b").Return(domain.NodeStorageDetail{NodeID: "b"}, nil)
	reader.EXPECT().ListClusterVolumes(gomock.Any(), domain.VolumeQuery{
		NodeID: "a", StackName: "prod", ServiceName: "prod_db", Status: "IN_USE", Limit: 1,
	}).Return(domain.ClusterVolumes{Volumes: []domain.VolumeSummary{{
		NodeID: "a", VolumeName: "data", Status: "IN_USE", SizingStatus: "PENDING", VolumesState: state,
	}}}, nil)
	reader.EXPECT().GetVolumeProfile(gomock.Any(), "b", "data", uint32(7)).Return(domain.VolumeProfile{
		Summary: domain.VolumeSummary{NodeID: "b", VolumeName: "data", Status: "UNUSED", SizingStatus: "TIMEOUT",
			SizedAt: &at, SizeBytes: new(uint64), VolumesState: state},
	}, nil)
	services.EXPECT().ListServices(gomock.Any(), swarm.ListServicesFilter{}).Return([]swarm.StackService{}, nil).Times(2)
	nodes.EXPECT().List(gomock.Any()).Return([]swarm.Node{{ID: "a"}, {ID: "b"}}, nil).Times(2)
	overview, err := h.GetClusterStorageOverview(t.Context())
	require.NoError(t, err)
	body, err := json.Marshal(overview)
	require.NoError(t, err)
	for _, want := range []string{`"expected_nodes":2`, `"fresh_filesystems_nodes":1`, `"fresh_volumes_nodes":0`, `"capacity_incomplete":true`, `"hostname":"new"`} {
		assert.Contains(t, string(body), want)
	}
	detail, err := h.GetNodeStorageDetail(t.Context(), generated.GetNodeStorageDetailParams{Node: "b"})
	require.NoError(t, err)
	body, err = json.Marshal(detail)
	require.NoError(t, err)
	assert.Contains(t, string(body), `"filesystems":[]`)
	assert.Contains(t, string(body), `"volumes":[]`)
	assert.NotContains(t, string(body), "filesystems_state")
	assert.NotContains(t, string(body), "volumes_state")
	volumes, err := h.ListClusterVolumes(t.Context(), generated.ListClusterVolumesParams{
		NodeID:      generated.NewOptString("a"),
		StackName:   generated.NewOptString("prod"),
		ServiceName: generated.NewOptString("prod_db"),
		Status:      generated.NewOptListClusterVolumesStatus("IN_USE"),
		Limit:       generated.NewOptUint32(1),
	})
	require.NoError(t, err)
	body, err = json.Marshal(volumes)
	require.NoError(t, err)
	for _, want := range []string{`"node_id":"a"`, `"volume_name":"data"`, `"sizing_status":"PENDING"`, `"attachments":[]`} {
		assert.Contains(t, string(body), want)
	}
	assert.NotContains(t, string(body), "size_bytes")
	assert.NotContains(t, string(body), "sized_at")
	profile, err := h.GetVolumeProfile(t.Context(), generated.GetVolumeProfileParams{Node: "b", Volume: "data", LookbackDays: generated.NewOptUint32(7)})
	require.NoError(t, err)
	body, err = json.Marshal(profile)
	require.NoError(t, err)
	for _, want := range []string{`"node_id":"b"`, `"size_bytes":0`, `"sized_at":"2026-12-27T06:00:00Z"`, `"references":[]`, `"timeline":[]`} {
		assert.Contains(t, string(body), want)
	}
}

func TestStorageUnavailable(t *testing.T) {
	h := &handler{}
	assertFailure := func(err error, status int, code string) {
		t.Helper()
		assertHTTPStatusError(t, err, status)
		assert.Equal(t, code, h.NewError(t.Context(), err).Response.ErrorCode)
	}
	_, err := h.GetClusterStorageOverview(t.Context())
	assertFailure(err, 503, "node_journal_disabled")
	_, err = h.GetNodeStorageDetail(t.Context(), generated.GetNodeStorageDetailParams{Node: "a"})
	assertFailure(err, 503, "node_journal_disabled")
	_, err = h.ListClusterVolumes(t.Context(), generated.ListClusterVolumesParams{})
	assertFailure(err, 503, "node_journal_disabled")
	_, err = h.GetVolumeProfile(t.Context(), generated.GetVolumeProfileParams{Node: "a", Volume: "data"})
	assertFailure(err, 503, "node_journal_disabled")
	ctrl := gomock.NewController(t)
	reader := journalmock.NewMockStorageReader(ctrl)
	h.storageProfiles = usecase.NewStorage(reader, swarm.NewMockNodeManager(ctrl), swarm.NewMockServiceManager(ctrl))
	reader.EXPECT().GetClusterStorageOverview(gomock.Any()).Return(domain.ClusterStorageOverview{}, domain.ErrJournalUnavailable)
	reader.EXPECT().GetNodeStorageDetail(gomock.Any(), "a").Return(domain.NodeStorageDetail{}, context.DeadlineExceeded)
	reader.EXPECT().GetVolumeProfile(gomock.Any(), "a", "data", uint32(90)).Return(domain.VolumeProfile{}, domain.ErrVolumeNotFound)
	_, err = h.GetClusterStorageOverview(t.Context())
	assertFailure(err, 503, "node_journal_unavailable")
	_, err = h.GetNodeStorageDetail(t.Context(), generated.GetNodeStorageDetailParams{Node: "a"})
	assertFailure(err, 503, "node_journal_unavailable")
	_, err = h.GetVolumeProfile(t.Context(), generated.GetVolumeProfileParams{Node: "a", Volume: "data", LookbackDays: generated.NewOptUint32(90)})
	assertFailure(err, 404, "volume_not_found")
}

func TestStorageOverviewDockerFailureAfterJournalRead(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"unavailable", swarm.NewDockerUnavailableError(errors.New("private diagnostic")), 503, "docker_unavailable"},
		{"timeout", context.DeadlineExceeded, 503, "docker_unavailable"},
		{"unexpected", errors.New("private diagnostic"), 500, "internal_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			reader := journalmock.NewMockStorageReader(ctrl)
			nodes := swarm.NewMockNodeManager(ctrl)
			reader.EXPECT().GetClusterStorageOverview(gomock.Any()).Return(domain.ClusterStorageOverview{}, nil)
			nodes.EXPECT().List(gomock.Any()).Return(nil, tc.err)
			h := &handler{storageProfiles: usecase.NewStorage(reader, nodes, swarm.NewMockServiceManager(ctrl))}
			_, err := h.GetClusterStorageOverview(t.Context())
			require.Error(t, err)
			failure := h.NewError(t.Context(), err)
			assert.Equal(t, tc.status, failure.StatusCode)
			assert.Equal(t, tc.code, failure.Response.ErrorCode)
			assert.NotContains(t, failure.Response.ErrorMessage, "private diagnostic")
		})
	}
}
