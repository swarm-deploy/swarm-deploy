package chat

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	assistantrepository "github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/deletion"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/syncpause"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	"go.uber.org/mock/gomock"
)

func TestOrphanStackThroughChat(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.MarshalWrite(w, map[string]any{
			"choices": []map[string]any{{"message": map[string]any{
				"tool_calls": []map[string]any{modelToolCall("op-orphan", engine.OperationPrepareToolName, `{"type":"stack_orphan","stack":"prod"}`)},
			}}},
		}))
	}))
	defer server.Close()

	dir := t.TempDir()
	cfg := &config.Config{Spec: config.Spec{GitOps: config.GitOpsSpec{Stacks: config.StacksSourceSpec{File: "stacks.yaml"}, Git: config.GitSpec{Repository: dir, Branch: "main"}}}}
	db := testutil.OpenSQLite(t)
	catalog := servicestore.NewSQLStore(db)
	ctrl := gomock.NewController(t)
	manager := swarm.NewMockServiceManager(ctrl)
	network := swarm.NewMockNetworkManager(ctrl)
	secrets := swarm.NewMockSecretManager(ctrl)
	configs := swarm.NewMockConfigManager(ctrl)
	manager.EXPECT().ListServices(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	network.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	secrets.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	configs.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	eventDispatcher := &dispatcher.NopDispatcher{}
	rt := modelstore.NewSQLStore(db)
	d := deletion.New(cfg, db, cfg, rt, deploymentstore.NewStore(db),
		syncpause.NewService(db, rt, cfg, eventDispatcher), eventDispatcher,
		&swarm.Swarm{Services: manager, Networks: network, Secrets: secrets, Configs: configs}, git.NewMockRepository(ctrl))
	d.BindQueue(func(string) bool { return false })
	for _, data := range []string{"- {name: prod, composeFile: stack.yaml}", "[]"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte(data), 0600))
		d.BeginReload()
		_, err := cfg.ReloadWithStackCommit(func(stacks []config.StackSpec) error {
			_, commitErr := d.CommitStacks(t.Context(), stacks, "revision")
			return commitErr
		}, dir)
		require.NoError(t, err)
		d.Activate("revision")
	}
	flow := usecase.NewStackDeletion(d, nil, catalog)
	executor := tools.NewExecutor(tools.Dependencies{
		Metrics:         metrics.NopMCP{},
		Services:        catalog,
		SwarmServices:   manager,
		Deletions:       flow,
		EventDispatcher: eventDispatcher,
		Spec:            cfg.Spec,
	})
	service := newTestChatService(Config{
		Localizer: testAssistantTexts(t, "ru"), SystemTimezone: time.UTC, Enabled: true,
		ModelName: "test-model", MaxTokens: 200,
		ConversationInMemoryTTL: time.Hour,
		ConversationHistory:     assistantrepository.NewConversationHistoryRepository(db),
		Deletions:               flow,
	}, newTestConversationStorage(), catalog,
		newTestModelProvider(server.URL, "", ""), executor, eventDispatcher, metrics.NopAssistant{})

	first := service.Chat(t.Context(), domain.ChatRequest{Message: "Оставь prod без управления"})
	require.Equal(t, domain.StatusCompleted, first.Status, first.Answer)
	require.NotNil(t, first.Selection)
	rows, err := d.List(t.Context())
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Contains(t, first.Answer, rows[0].ID)
	confirmed := service.Chat(t.Context(), domain.ChatRequest{ConversationID: first.ConversationID, Message: "да"})
	require.Equal(t, domain.StatusCompleted, confirmed.Status, confirmed.Answer)
	assert.Nil(t, confirmed.Selection)
	assert.EqualValues(t, 1, requests.Load(), "confirmation must not call the model")
	rows, err = d.List(t.Context())
	require.NoError(t, err)
	assert.Empty(t, rows)
}
