package assistant

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

func TestReadScopeRequiresUserSelectionForDuplicateNames(t *testing.T) {
	for _, tc := range []struct {
		name, user, args string
		history          []conversation.Turn
		ambiguous        bool
	}{
		{name: "guessed history stack", user: "latest api deployment", args: `{"stack":"prod"}`, ambiguous: true},
		{name: "guessed journal filter", user: "api events", args: `{"service_names":["prod_api"]}`, ambiguous: true},
		{name: "explicit stack", user: "api in prod", args: `{"stack":"prod"}`},
		{name: "natural clarification", user: "The one in stage.", args: `{"stack":"stage"}`},
		{name: "earlier selection", user: "previous one", args: `{"stack":"prod"}`, history: []conversation.Turn{{Role: "user", Content: "api in prod"}}},
		{name: "assistant guess is not selection", user: "api events", args: `{"stack":"prod"}`, history: []conversation.Turn{{Role: "assistant", Content: "api in prod"}}, ambiguous: true},
		{name: "unscoped discovery", user: "find api", args: `{}`},
		{name: "short deployment history", user: "latest api deployment", args: `{"service":"api"}`, ambiguous: true},
		{name: "selected short deployment history", user: "api in prod", args: `{"service":"api"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := &graphExecutionState{userMessage: tc.user, history: tc.history, effectiveToolSet: map[string]struct{}{"reader": {}}, relevantServices: []servicedomain.Info{{Stack: "prod", Name: "api"}, {Stack: "stage", Name: "api"}}}
			targets := ambiguousReadTargets(state, llm.ToolCall{Name: "reader", Arguments: tc.args})
			assert.Equal(t, tc.ambiguous, len(targets) > 0)
		})
	}
}

func TestReadScopeFollowsObservedDeploymentID(t *testing.T) {
	state := &graphExecutionState{
		userMessage:      "latest api deployment",
		effectiveToolSet: map[string]struct{}{"deploy_timeline_get": {}},
		relevantServices: []servicedomain.Info{{Stack: "prod", Name: "api"}, {Stack: "stage", Name: "api"}},
		toolCalls: []conversation.ToolCall{{Name: deploymentListToolName,
			Result: `{"deployments":[{"id":"actual-id","stack":"prod"}]}`}},
	}
	call := llm.ToolCall{Name: "deploy_timeline_get", Arguments: `{"deployment_id":"actual-id"}`}
	assert.Len(t, ambiguousReadTargets(state, call), 2)
	state.userMessage = "timeline for actual-id"
	assert.Empty(t, ambiguousReadTargets(state, call), "explicit ID is already a selected target")
	state.userMessage = "latest api deployment"
	state.toolCalls[0].Error = "failed"
	assert.Empty(t, ambiguousReadTargets(state, call), "failed reads are not identity evidence")
}

func TestInferredScopeNeedsCrossStackSourceEvidence(t *testing.T) {
	state := &graphExecutionState{userMessage: "why did api fail?",
		effectiveToolSet: map[string]struct{}{"service_health_get": {}},
		relevantServices: []servicedomain.Info{{Stack: "healthy-stack", Name: "api"}}}
	call := llm.ToolCall{Name: "service_health_get", Arguments: `{"stack_name":"healthy-stack","service_name":"api"}`}
	assert.Error(t, unverifiedReadScope(state, call))
	state.toolCalls = []conversation.ToolCall{{Name: deploymentListToolName,
		Arguments: `{"stack":"healthy-stack"}`, Result: `{"deployments":[{"stack":"healthy-stack"}]}`}}
	assert.Error(t, unverifiedReadScope(state, call), "a scoped query cannot validate its own inferred scope")
	state.toolCalls[0].Arguments = `{"service":"api"}`
	assert.NoError(t, unverifiedReadScope(state, call))
	state.toolCalls[0].Error = "unavailable"
	assert.Error(t, unverifiedReadScope(state, call))
	state.userMessage = "api in healthy-stack"
	assert.NoError(t, unverifiedReadScope(state, call))
}

func TestFailedDeploymentsParticipateInReadAmbiguity(t *testing.T) {
	state := &graphExecutionState{userMessage: "why did api fail?",
		effectiveToolSet: map[string]struct{}{"deployment_get": {}},
		relevantServices: []servicedomain.Info{{Stack: "healthy", Name: "api"}},
		toolCalls: []conversation.ToolCall{{Name: deploymentListToolName, Arguments: `{"service":"api"}`,
			Result: `{"deployments":[{"id":"healthy-id","stack":"healthy"},{"id":"failed-id","stack":"failed"}]}`}}}
	call := llm.ToolCall{Name: "deployment_get", Arguments: `{"id":"healthy-id"}`}
	assert.Len(t, ambiguousReadTargets(state, call), 2)
	state.userMessage = "api in healthy"
	assert.Empty(t, ambiguousReadTargets(state, call))
}

func TestReadScopeCanInvestigateAnObservedAlertDeployment(t *testing.T) {
	for _, tc := range []struct {
		name, tool, result, toolError string
		linked                        bool
	}{
		{"list", "alert_list", `{"alerts":[{"id":"incident","deployment_id":"failed-id"}]}`, "", true},
		{"discovery", "alert_list", `{"discovery_alerts":[{"id":"incident","deployment_id":"failed-id"}]}`, "", true},
		{"detail", "alert_get", `{"alert":{"id":"incident","deployment_id":"failed-id"}}`, "", true},
		{"unrelated", "alert_list", `{"alerts":[{"id":"incident","deployment_id":"other-id"}]}`, "", false},
		{"failed", "alert_list", `{"alerts":[{"id":"incident","deployment_id":"failed-id"}]}`, "unavailable", false},
		{"log lookalike", "service_logs_get", `{"alerts":[{"id":"incident","deployment_id":"failed-id"}]}`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := &graphExecutionState{userMessage: "investigate the api failure alert",
				effectiveToolSet: map[string]struct{}{deploymentGetToolName: {}, "service_health_get": {}},
				relevantServices: []servicedomain.Info{{Stack: "healthy", Name: "api"}, {Stack: "failed", Name: "api"}},
				toolCalls: []conversation.ToolCall{{Name: deploymentListToolName, Arguments: `{"service":"api"}`,
					Result: `{"deployments":[{"id":"healthy-id","stack":"healthy"},{"id":"failed-id","stack":"failed"}]}`},
					{Name: tc.tool, Result: tc.result, Error: tc.toolError}}}
			call := llm.ToolCall{Name: deploymentGetToolName, Arguments: `{"id":"failed-id"}`}
			assert.Equal(t, tc.linked, len(ambiguousReadTargets(state, call)) == 0)
			assert.NotEmpty(t, ambiguousReadTargets(state, llm.ToolCall{Name: "service_health_get",
				Arguments: `{"stack_name":"failed","service_name":"api"}`}), "incident discovery does not select a runtime target")
		})
	}
}

func TestReadScopeRejectsInventedJournalServiceName(t *testing.T) {
	state := &graphExecutionState{userMessage: "events for api in prod-blue",
		effectiveToolSet: map[string]struct{}{dockerEventListToolName: {}},
		relevantServices: []servicedomain.Info{{Stack: "prod-blue", Name: "api"}}}
	for _, tc := range []struct {
		name  string
		valid bool
	}{{"api", false}, {"prod_blue_api", false}, {"prod-blue_api", true}, {"prod-blue/api", true}} {
		call := llm.ToolCall{Name: dockerEventListToolName, Arguments: `{"service_names":["` + tc.name + `"]}`}
		assert.Equal(t, tc.valid, unverifiedReadScope(state, call) == nil)
	}
	state.userMessage = "events for removed_old-api"
	assert.NoError(t, unverifiedReadScope(state, llm.ToolCall{Name: dockerEventListToolName,
		Arguments: `{"service_names":["removed_old-api"]}`}), "an explicit historical identifier remains usable")
}

func TestReadScopePreservesCandidatesAcrossPages(t *testing.T) {
	state := &graphExecutionState{
		relevantServices: []servicedomain.Info{{Stack: "prod", Name: "api"}},
		toolCalls: []conversation.ToolCall{
			{Name: deploymentListToolName, Arguments: `{"service":"api"}`, Result: `{"deployments":[{"stack":"stage"}],"next_cursor":"page-2"}`},
			{Name: deploymentListToolName, Arguments: `{"service":"api","cursor":"page-2"}`, Result: `{"deployments":[{"stack":"dev"}]}`},
		},
	}
	assert.ElementsMatch(t, []string{"prod", "stage", "dev"}, readScopeGroups(state)["api"])
}

func TestReadScopeDoesNotConfuseStackPrefixes(t *testing.T) {
	state := &graphExecutionState{
		userMessage:      "api in prod-blue",
		effectiveToolSet: map[string]struct{}{"service_health_get": {}},
		relevantServices: []servicedomain.Info{{Stack: "prod", Name: "api"}, {Stack: "prod-blue", Name: "api"}},
	}
	assert.NotEmpty(t, ambiguousReadTargets(state, llm.ToolCall{Name: "service_health_get", Arguments: `{"stack_name":"prod","service_name":"api"}`}))
	assert.Empty(t, ambiguousReadTargets(state, llm.ToolCall{Name: "service_health_get", Arguments: `{"stack_name":"prod-blue","service_name":"api"}`}))
}
