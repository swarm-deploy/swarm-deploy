package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestNodeLabelEndpointsPublishValidatedRequestsBeforeDocker(t *testing.T) {
	const labels = "/api/v1/nodes/node-1/labels"
	for _, tc := range []struct {
		name, method, path, body string
		user, key, value         string
		action                   events.NodeLabelAction
		dockerErr, publishErr    error
		status                   int
	}{
		{
			name: "add", method: http.MethodPost, path: labels, body: `{"key":" region ","value":"eu"}`,
			user: "alice", key: "region", value: "eu", action: events.NodeLabelActionSet, status: http.StatusNoContent,
		},
		{
			name: "update with empty value", method: http.MethodPut, path: labels + "/region", body: `{"value":""}`,
			key: "region", action: events.NodeLabelActionSet, status: http.StatusNoContent,
		},
		{
			name: "remove rejected by Docker", method: http.MethodDelete, path: labels + "/region",
			user: "alice", key: "region", action: events.NodeLabelActionRemove,
			dockerErr: swarm.ErrNodeUpdateConflict, status: http.StatusConflict,
		},
		{
			name: "publication failure preserves the mutation", method: http.MethodDelete, path: labels + "/region",
			key: "region", action: events.NodeLabelActionRemove,
			publishErr: errors.New("outbox unavailable"), status: http.StatusNoContent,
		},
		{name: "invalid add", method: http.MethodPost, path: labels, body: `{"key":" ","value":"eu"}`, status: http.StatusBadRequest},
		{name: "invalid update", method: http.MethodPut, path: labels + "/region", body: `{}`, status: http.StatusBadRequest},
		{name: "invalid remove", method: http.MethodDelete, path: labels + "/%20", status: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			publisher := dispatcher.NewMockDispatcher(ctrl)
			nodes := swarm.NewMockNodeManager(ctrl)
			if tc.action != "" {
				request := &events.NodeLabelsChangeRequested{
					NodeID: "node-1", Action: tc.action, Key: tc.key, Username: tc.user,
				}
				if tc.action == events.NodeLabelActionSet {
					request.Value = &tc.value
					gomock.InOrder(
						publisher.EXPECT().Publish(gomock.Any(), request).Return(tc.publishErr),
						nodes.EXPECT().SetLabel(gomock.Any(), swarm.NodeLabelUpdateRequest{
							NodeID: "node-1", Key: tc.key, Value: tc.value,
						}).Return(tc.dockerErr),
					)
				} else {
					gomock.InOrder(
						publisher.EXPECT().Publish(gomock.Any(), request).Return(tc.publishErr),
						nodes.EXPECT().DeleteLabel(gomock.Any(), "node-1", tc.key).Return(tc.dockerErr),
					)
				}
			}

			h := &handler{
				nodeManager: nodes, eventDispatcher: dispatcher.NewEnrichableDispatcher(security.EnrichEvent(), publisher),
			}
			server, err := generated.NewServer(h, h, generated.WithErrorHandler(HandleHTTPError))
			require.NoError(t, err)
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			if tc.user != "" {
				req = req.WithContext(security.ContextWithUser(req.Context(), security.User{Name: tc.user}))
			}
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, req)
			assert.Equal(t, tc.status, rec.Code, rec.Body.String())
		})
	}
}
