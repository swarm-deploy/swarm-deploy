package handlers

import (
	"testing"

	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"go.uber.org/mock/gomock"
)

func newTestModelCompleter(t *testing.T) assistantdomain.Completer {
	t.Helper()
	return assistantdomain.NewMockCompleter(gomock.NewController(t))
}
