package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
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

func TestStorageHTTPEndpoints(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := journalmock.NewMockStorageReader(ctrl)
	services := swarm.NewMockServiceManager(ctrl)
	nodes := swarm.NewMockNodeManager(ctrl)
	h := &handler{storageProfiles: usecase.NewStorage(reader, nodes, services)}
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
	require.NoError(t, err)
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
	for _, tc := range []struct {
		url          string
		want, absent []string
	}{
		{"/api/v1/swarm/storage", []string{`"expected_nodes":2`, `"fresh_filesystems_nodes":1`, `"fresh_volumes_nodes":0`, `"capacity_incomplete":true`, `"hostname":"new"`}, nil},
		{"/api/v1/swarm/nodes/b/storage", []string{`"filesystems":[]`, `"volumes":[]`}, []string{"filesystems_state", "volumes_state"}},
		{"/api/v1/swarm/storage/volumes?node_id=a&stack_name=prod&service_name=prod_db&status=IN_USE&limit=1",
			[]string{`"node_id":"a"`, `"volume_name":"data"`, `"sizing_status":"PENDING"`, `"attachments":[]`},
			[]string{"size_bytes", "sized_at"}},
		{"/api/v1/swarm/nodes/b/storage/volumes/data", []string{`"node_id":"b"`, `"size_bytes":0`, `"sized_at":"2026-12-27T06:00:00Z"`, `"references":[]`, `"timeline":[]`}, nil},
	} {
		t.Run(tc.url, func(t *testing.T) {
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.url, nil))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			for _, want := range tc.want {
				assert.Contains(t, rec.Body.String(), want)
			}
			for _, absent := range tc.absent {
				assert.NotContains(t, rec.Body.String(), absent)
			}
		})
	}
}

func TestStorageHTTPUnavailableAndInvalidQueries(t *testing.T) {
	h := &handler{}
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
	require.NoError(t, err)
	for _, tc := range []struct {
		url  string
		code int
	}{
		{"/api/v1/swarm/storage", 503},
		{"/api/v1/swarm/nodes/a/storage", 503},
		{"/api/v1/swarm/storage/volumes", 503},
		{"/api/v1/swarm/nodes/a/storage/volumes/data", 503},
		{"/api/v1/swarm/storage/volumes?status=bad", 400},
		{"/api/v1/swarm/storage/volumes?limit=0", 400},
		{"/api/v1/swarm/nodes/a/storage/volumes/data?lookback_days=91", 400},
	} {
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.url, nil))
		assert.Equal(t, tc.code, rec.Code, tc.url+": "+rec.Body.String())
		if tc.code == http.StatusServiceUnavailable {
			assert.Contains(t, rec.Body.String(), `"error_code":"node_journal_disabled"`)
		}
	}

	ctrl := gomock.NewController(t)
	reader := journalmock.NewMockStorageReader(ctrl)
	h.storageProfiles = usecase.NewStorage(reader, swarm.NewMockNodeManager(ctrl), swarm.NewMockServiceManager(ctrl))
	reader.EXPECT().GetClusterStorageOverview(gomock.Any()).Return(domain.ClusterStorageOverview{}, domain.ErrJournalUnavailable)
	reader.EXPECT().GetNodeStorageDetail(gomock.Any(), "a").Return(domain.NodeStorageDetail{}, context.DeadlineExceeded)
	reader.EXPECT().GetVolumeProfile(gomock.Any(), "a", "data", uint32(90)).Return(domain.VolumeProfile{}, domain.ErrVolumeNotFound)
	for _, tc := range []struct {
		url     string
		code    int
		failure string
	}{
		{"/api/v1/swarm/storage", 503, "node_journal_unavailable"},
		{"/api/v1/swarm/nodes/a/storage", 503, "node_journal_unavailable"},
		{"/api/v1/swarm/nodes/a/storage/volumes/data?lookback_days=90", 404, "volume_not_found"},
	} {
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.url, nil))
		assert.Contains(t, rec.Body.String(), `"error_code":"`+tc.failure+`"`)
		assert.Equal(t, tc.code, rec.Code, tc.url+": "+rec.Body.String())
	}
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
			server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
			require.NoError(t, err)
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/swarm/storage", nil))
			require.Equal(t, tc.status, rec.Code)
			assert.Contains(t, rec.Body.String(), `"error_code":"`+tc.code+`"`)
			assert.NotContains(t, rec.Body.String(), "private diagnostic")
		})
	}
}
