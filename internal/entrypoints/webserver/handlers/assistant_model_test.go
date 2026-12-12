package handlers

import (
	"testing"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"go.uber.org/mock/gomock"
)

func newTestModelDependencies(t *testing.T) (llm.Completer, llm.Embedder) {
	t.Helper()
	controller := gomock.NewController(t)
	return llm.NewMockCompleter(controller), llm.NewMockEmbedder(controller)
}
