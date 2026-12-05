package assistant

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/metrics"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/alertmanagement"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/imagepin"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/model"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/modelstore"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"github.com/swarm-deploy/swarm-deploy/internal/testutil"
	"github.com/swarm-deploy/swarm-deploy/internal/usecase"
	"go.uber.org/mock/gomock"
)

func TestPinRunningImageThroughChat(t *testing.T) {
	for _, tt := range []struct {
		name       string
		singleLoop bool
	}{
		{name: "router"},
		{name: "single loop", singleLoop: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testPinRunningImageThroughChat(t, tt.singleLoop)
		})
	}
}

func testPinRunningImageThroughChat(t *testing.T, singleLoop bool) {
	t.Helper()
	const digest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		message := pinImageModelMessage(t, r, requests.Add(1), singleLoop)
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.MarshalWrite(w, map[string]any{
			"choices": []map[string]any{{"message": message}},
		}))
	}))
	defer server.Close()

	dir := t.TempDir()
	repo, err := gogit.PlainInit(dir, false)
	require.NoError(t, err)
	tree, err := repo.Worktree()
	require.NoError(t, err)
	const initial = "services:\n  cadvisor: {image: cadvisor:1.8, environment: [KEEP=yes]}\n  worker: {image: worker:2}\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stack.yaml"), []byte(initial), 0o600))
	_, err = tree.Add("stack.yaml")
	require.NoError(t, err)
	base, err := tree.Commit("test manifest", &gogit.CommitOptions{
		Author: &object.Signature{Name: "test", Email: "test@example.com"},
	})
	require.NoError(t, err)
	head, err := repo.Head()
	require.NoError(t, err)
	cfg := &config.Config{Spec: config.Spec{
		DataDir:   t.TempDir(),
		Assistant: config.AssistantSpec{},
		GitOps: config.GitOpsSpec{
			Stacks: config.StacksSourceSpec{File: "stacks.yaml"},
			Git: config.GitSpec{Repository: "unused", Branch: "other", Push: &config.GitPushSpec{
				Repository: dir, Branch: head.Name().Short(),
			}},
		},
	}}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks.yaml"), []byte(
		"stacks:\n  - name: prod\n    composeFile: stack.yaml\n",
	), 0o600))
	_, err = cfg.Reload(dir)
	require.NoError(t, err)

	db := testutil.OpenSQLite(t)
	catalog := modelstore.NewSQLStore(db)
	require.NoError(t, catalog.ReplaceStack(t.Context(), "prod", []model.Info{{Stack: "prod", Name: "cadvisor"}}))
	manager := swarm.NewMockServiceManager(gomock.NewController(t))
	manager.EXPECT().ListTasks(gomock.Any(), "prod_cadvisor").Return([]swarm.ServiceTask{
		{CurrentState: swarm.TaskStateRunning, Spec: swarm.NewTaskSpec(dockerswarm.TaskSpec{
			ContainerSpec: &dockerswarm.ContainerSpec{Image: "cadvisor:1.8@" + digest},
		})},
	}, nil).Times(2)
	proposals, err := imagepin.New(cfg, cfg.Spec.GitOps.Git, cfg.Spec.DataDir)
	require.NoError(t, err)
	pinner := usecase.NewServiceImagePinner(catalog, manager, proposals)
	eventModule := &event.Module{Dispatcher: &dispatcher.NopDispatcher{}}
	executor := tools.NewExecutor(
		&resources.Module{ServiceStore: catalog}, nil, &gitops.Module{}, nil, pinner, nil,
		&alertmanagement.Module{}, eventModule, &swarm.Swarm{Services: manager}, nil, nil, nil, nil, nil,
		metrics.NewGroup(metrics.CreateGroupParams{}).MCP, cfg.Spec,
	)
	historyStorage := conversation.NewSQLHistoryStorage(db)
	service, err := NewService(t.Context(), Config{
		Localizer: testAssistantTexts(t, "ru"), SystemTimezone: time.UTC, Enabled: true,
		ModelName: "test-model", BaseURL: server.URL, MaxTokens: 200,
		ConversationInMemoryTTL: time.Hour,
		ConversationHistory:     historyStorage,
		PrepareImagePin:         pinner.Prepare,
		RoutingEvalSingleLoop:   singleLoop,
	}, catalog, newRAGRepository(t), newTestModelProvider(server.URL, "", ""),
		newTestModelProvider(server.URL, "", ""), executor, eventModule.Dispatcher, metrics.NopAssistant{})
	require.NoError(t, err)

	message := "Закрепи в Git образ, который сейчас запущен у prod/cadvisor"
	wantRequests := int32(1)
	if singleLoop {
		message = "запинь cadvisor"
		wantRequests = 2
	}
	first := service.Chat(t.Context(), ChatRequest{Message: message})
	require.Equal(t, StatusCompleted, first.Status, first.Answer)
	require.NotNil(t, first.Selection)
	assert.Equal(t, wantRequests, requests.Load())
	assert.Contains(t, first.Answer, "`prod/cadvisor`")
	assert.Contains(t, first.Answer, "Запущенных задач: 1")
	assert.Contains(t, first.Answer, "`cadvisor:1.8`")
	assert.Contains(t, first.Answer, "`cadvisor:1.8@"+digest+"`")
	if singleLoop {
		history, found, historyErr := historyStorage.ReadChat(t.Context(), first.ConversationID)
		require.NoError(t, historyErr)
		require.True(t, found)
		require.Len(t, history.Turns, 2)
		calls := history.Turns[1].ToolCalls
		require.Len(t, calls, 2)
		assert.Equal(t, "tools_load", calls[0].Name)
		assert.Equal(t, "service_image_pin", calls[1].Name)
		assert.JSONEq(t, `{"target":"cadvisor"}`, calls[1].Arguments)
	}
	branches, err := repo.Branches()
	require.NoError(t, err)
	require.NoError(t, branches.ForEach(func(ref *plumbing.Reference) error {
		assert.Equal(t, head.Name(), ref.Name(), "preparation must not publish a branch")
		return nil
	}))

	confirmed := service.Chat(t.Context(), ChatRequest{ConversationID: first.ConversationID, Message: "да"})
	require.Equal(t, StatusCompleted, confirmed.Status, confirmed.Answer)
	assert.Nil(t, confirmed.Selection)
	assert.Equal(t, wantRequests, requests.Load(), "confirmation must not call the model")
	require.Len(t, confirmed.Artifacts, 1)
	branchArtifact := confirmed.Artifacts[0]
	assert.Equal(t, conversation.ArtifactTypeGitBranch, branchArtifact.Type)
	assert.Regexp(t, regexp.MustCompile(`^prod-cadvisor-pin-image-.+`), branchArtifact.Label)
	history, found, err := service.GetChat(t.Context(), confirmed.ConversationID)
	require.NoError(t, err)
	require.True(t, found)
	require.NotEmpty(t, history.Messages)
	assert.Equal(t, confirmed.Artifacts, history.Messages[len(history.Messages)-1].Artifacts)
	proposal, err := repo.Reference(plumbing.NewBranchReferenceName(branchArtifact.Label), true)
	require.NoError(t, err)
	revision, err := repo.CommitObject(proposal.Hash())
	require.NoError(t, err)
	assert.Equal(t, []plumbing.Hash{base}, revision.ParentHashes)
	file, err := revision.File("stack.yaml")
	require.NoError(t, err)
	body, err := file.Contents()
	require.NoError(t, err)
	assert.Equal(t,
		"services:\n  cadvisor: {image: cadvisor:1.8@"+digest+", environment: [KEEP=yes]}\n  worker: {image: worker:2}\n",
		body,
	)
}

func pinImageModelMessage(t *testing.T, r *http.Request, call int32, singleLoop bool) map[string]any {
	t.Helper()
	if !singleLoop {
		return map[string]any{
			"content": `{"route":"services","capabilities":["service_operations"],"operation":{"type":"service_image_pin","target":"prod/cadvisor"},"scoped_request":""}`,
		}
	}
	var request struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
		Tools []routingEvalTool `json:"tools"`
	}
	if !assert.NoError(t, json.UnmarshalRead(r.Body, &request)) {
		return map[string]any{"content": "invalid request"}
	}
	var pinDefinition *routingEvalToolFunction
	for _, tool := range request.Tools {
		if tool.Function.Name == "service_image_pin" {
			pinDefinition = &tool.Function
		}
	}
	name, arguments := "tools_load", `{"names":["service_image_pin"]}`
	switch call {
	case 1:
		assert.Nil(t, pinDefinition, "pin schema must first be loaded from the catalog")
		var catalogEntry string
		for _, message := range request.Messages {
			for _, line := range strings.Split(message.Content, "\n") {
				if strings.HasPrefix(line, "- service_image_pin [loadable]:") {
					catalogEntry = line
				}
			}
		}
		assert.Contains(t, catalogEntry, "pending operation")
		assert.Contains(t, catalogEntry, "запинь <service>")
		assert.Contains(t, catalogEntry, `FIRST call tools_load with {"names":["service_image_pin"]}`)
		assert.Contains(t, catalogEntry, "backend reads Git and running tasks")
	case 2:
		if assert.NotNil(t, pinDefinition) {
			assert.Contains(t, pinDefinition.Description, "backend reads Git and running tasks")
			assert.Equal(t, []any{"target"}, pinDefinition.Parameters["required"])
			assert.Equal(t, map[string]any{
				"target": map[string]any{
					"type": "string", "description": "Literal stack/service or service target from the user request.",
				},
			}, pinDefinition.Parameters["properties"])
		}
		name, arguments = "service_image_pin", `{"target":"cadvisor"}`
	default:
		assert.Fail(t, "unexpected completion after pending operation was staged")
		return map[string]any{"content": "unexpected completion"}
	}
	return map[string]any{"tool_calls": []map[string]any{{
		"id": name, "type": "function", "function": map[string]any{"name": name, "arguments": arguments},
	}}}
}
