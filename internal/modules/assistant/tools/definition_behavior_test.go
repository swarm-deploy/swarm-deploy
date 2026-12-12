package tools

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools/routing"
)

func TestToolDefinitionsDeclareWritableAndTerminalBehavior(t *testing.T) {
	testCases := []struct {
		name                  string
		tool                  routing.Tool
		writable              bool
		terminal              bool
		terminalOnError       bool
		incidentInvestigation bool
	}{
		{name: "deploy sync", tool: NewSync(nil), writable: true, terminal: true},
		{name: "service replicas", tool: NewSetServiceReplicas(nil, nil), writable: true, terminal: true},
		{name: "service restart", tool: NewRestartService(nil, nil), writable: true, terminal: true},
		{name: "pause set", tool: NewSyncPauseSet(nil), writable: true, terminal: true},
		{name: "pause resume", tool: NewSyncPauseResume(nil), writable: true, terminal: true},
		{name: "pause get", tool: NewSyncPauseGet(nil)},
		{name: "prompt injection report", tool: NewReportPromptInjection(nil), terminal: true},
		{name: "postmortem generate", tool: NewPostmortemGenerate(nil), terminal: true, terminalOnError: true},
		{name: "service spec", tool: NewGetServiceSpec(nil)},
		{name: "date", tool: NewDate(time.UTC)},
		{name: "alert get", tool: NewAlertGet(nil), incidentInvestigation: true},
		{name: "service health", tool: NewServiceHealthGet(nil, nil, nil, nil), incidentInvestigation: true},
		{name: "service logs", tool: NewGetServiceLogs(nil), incidentInvestigation: true},
		{name: "service task logs", tool: NewGetTaskLogs(nil), incidentInvestigation: true},
		{name: "git repository diagnostics", tool: NewGitRepositoryDiagnostics(nil, nil, nil, ""), incidentInvestigation: true},
		{name: "service web route ping", tool: NewPingWebRoutes(nil), incidentInvestigation: true},
		{name: "TLS certificate check", tool: NewTLSCertificateCheck(), incidentInvestigation: true},
		{name: "outbox status", tool: NewOutboxStatusGet(nil), incidentInvestigation: true},
		{name: "alert list", tool: NewAlertList(nil)},
		{name: "deployment list", tool: NewDeploymentList(nil)},
		{name: "service list", tool: NewServiceList(nil)},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			definition := testCase.tool.Definition()
			assert.Equal(t, testCase.writable, definition.Writable, "writable flag")
			assert.Equal(t, testCase.terminal, definition.Terminal, "terminal flag")
			assert.Equal(t, testCase.terminalOnError, definition.TerminalOnError, "terminal on error flag")
			assert.Equal(t, testCase.incidentInvestigation, definition.IncidentInvestigation,
				"incident investigation flag")
		})
	}
}
