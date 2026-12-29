package handlers

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/cluster/domain/journalmock"
	"go.uber.org/mock/gomock"
)

func TestGetClusterInfoReflectsJournalAvailability(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := journalmock.NewMockJournalReader(ctrl)

	disabled, err := (&handler{}).GetClusterInfo(t.Context())
	require.NoError(t, err)
	assert.False(t, disabled.JournalEnabled)

	enabled, err := (&handler{journal: reader}).GetClusterInfo(t.Context())
	require.NoError(t, err)
	assert.True(t, enabled.JournalEnabled)
}

func TestListClusterJournalEventsMapsQueryAndResponse(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := journalmock.NewMockJournalReader(ctrl)
	from := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	occurredAt := from.Add(time.Hour)
	receivedAt := occurredAt.Add(time.Second)
	exitCode := int32(137)

	reader.EXPECT().SearchEvents(gomock.Any(), domain.JournalQuery{
		From: from, NodeIDs: []string{"node-1"}, StackNames: []string{"infra"},
		ServiceNames: []string{"postgres"}, TaskIDs: []string{"task-1"}, ObjectTypes: []string{"container"},
		MinimumSeverity: domain.JournalSeverityWarning, Limit: 50, Cursor: "next",
	}).Return(domain.JournalEventPage{
		Events: []domain.JournalEvent{{
			ID: "9a0bb7bb-8878-4a43-8735-d97abb45b1a3", ProducerID: "producer", NodeID: "node-1",
			Sequence: 42, OccurredAt: occurredAt, ReceivedAt: receivedAt, Source: "docker_events", Scope: "local",
			ObjectType: "container", Action: "die", ActorID: "container-1", ActorName: "postgres.1",
			StackName: "infra", ServiceName: "postgres", ContainerID: "container-1", Image: "postgres:16",
			ExitCode: &exitCode, Attributes: map[string]string{"reason": "oom_killed"},
			Severity: domain.JournalSeverityError, SeverityReason: "container_exit_non_zero", Classifier: "docker-events/v1",
		}},
		NextCursor: "following",
	}, nil)

	response, err := (&handler{journal: reader}).ListClusterJournalEvents(t.Context(), generated.ListClusterJournalEventsParams{
		From: from, NodeID: []string{"node-1"}, StackName: []string{"infra"}, ServiceName: []string{"postgres"},
		TaskID: []string{"task-1"}, ObjectType: []string{"container"},
		MinimumSeverity: generated.NewOptClusterJournalSeverity(generated.ClusterJournalSeverityWarning),
		Limit:           generated.NewOptInt32(50), Cursor: generated.NewOptString("next"),
	})
	require.NoError(t, err)
	page, ok := response.(*generated.ClusterJournalEventsResponse)
	require.True(t, ok)
	require.Len(t, page.Events, 1)
	assert.Equal(t, generated.ClusterJournalSeverityError, page.Events[0].Severity)
	assert.Equal(t, int32(137), page.Events[0].ExitCode.Value)
	assert.Equal(t, "following", page.NextCursor.Value)
}

func TestClusterJournalErrorsHaveStableHTTPStatus(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := journalmock.NewMockJournalReader(ctrl)
	id := "9a0bb7bb-8878-4a43-8735-d97abb45b1a3"
	reader.EXPECT().GetEvent(gomock.Any(), id).Return(domain.JournalEvent{}, domain.ErrJournalEventNotFound)

	_, err := (&handler{journal: reader}).GetClusterJournalEvent(t.Context(), generated.GetClusterJournalEventParams{ID: id})
	var statusErr *statusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusNotFound, statusErr.StatusCode())
	assert.Equal(t, "journal_event_not_found", statusErr.APIError().Response.ErrorCode)

	_, err = (&handler{}).ListClusterJournalEvents(context.Background(), generated.ListClusterJournalEventsParams{})
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusNotFound, statusErr.StatusCode())
	assert.Equal(t, "node_journal_disabled", statusErr.APIError().Response.ErrorCode)
	assert.ErrorIs(t, clusterJournalHTTPError(domain.ErrJournalQueryInvalid), domain.ErrJournalQueryInvalid)
	unexpected := errors.New("unexpected")
	assert.ErrorIs(t, clusterJournalHTTPError(unexpected), unexpected)
}
