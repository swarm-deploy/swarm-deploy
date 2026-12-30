package handlers

import (
	"testing"

	"github.com/stretchr/testify/require"
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	assistanthttp "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/handlers/assistant"
	assistantmodule "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant"
	assistantdomain "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/shared/weblinks"
	"go.uber.org/mock/gomock"
)

func newTestModelCompleter(t *testing.T) assistantdomain.Completer {
	t.Helper()
	return assistantdomain.NewMockCompleter(gomock.NewController(t))
}

func newTestAssistantHandler(service assistantmodule.Assistant, localizer *texts.Localizer) *handler {
	return &handler{AssistantHandler: assistanthttp.New(service, localizer, weblinks.Router{}, nil, nil)}
}

func newTestAssistantServer(t *testing.T, service assistantmodule.Assistant, localizer *texts.Localizer) *generated.Server {
	t.Helper()
	h := newTestAssistantHandler(service, localizer)
	server, err := generated.NewServer(h, h, generated.WithErrorHandler(assistanthttp.LocalizedHTTPErrorHandler(localizer, HandleHTTPError)))
	require.NoError(t, err)
	return server
}
