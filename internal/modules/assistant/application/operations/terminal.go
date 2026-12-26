package operations

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/tools"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/deletion"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/imagepin"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/selfheal"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/syncpause"
)

// TerminalToolResult contains a formatted user-facing response for a terminal tool invocation.
type TerminalToolResult struct {
	// Text is the localized user-facing reply.
	Text string
	// Navigation contains destinations derived from the tool result.
	Navigation []domain.Navigation
	// Artifacts contains durable artifacts produced by the tool.
	Artifacts []domain.Artifact
	// PersistedReplySequence is set when the tool already persisted the assistant turn atomically.
	PersistedReplySequence *int
}

// FinalizeTerminalToolError formats a deterministic failure reply for a terminal-on-error tool.
func FinalizeTerminalToolError(localizer *texts.Localizer, toolName string) (TerminalToolResult, error) {
	if toolName == string(config.AssistantToolNamePostmortemGenerate) {
		return terminalText(localizer.Text("result.postmortem_failed")), nil
	}
	return TerminalToolResult{}, fmt.Errorf("terminal error formatter is not configured for tool %q", toolName)
}

// FinalizeTerminalToolResult formats the user-facing answer for a successful terminal tool result.
func FinalizeTerminalToolResult(localizer *texts.Localizer, toolName, result string) (TerminalToolResult, error) {
	switch toolName {
	case string(config.AssistantToolNameAssistantPromptInjectionReport):
		return terminalText(localizer.Text("result.injection_rejected")), nil
	case string(config.AssistantToolNameDeploySyncTrigger):
		return finalizeSyncToolResult(localizer, result)
	case string(config.AssistantToolNameSyncPauseSet), string(config.AssistantToolNameSyncPauseResume):
		return finalizePauseToolResult(localizer, toolName, result)
	case string(config.AssistantToolNameServiceRestartTrigger), string(config.AssistantToolNameServiceReplicasSet):
		return finalizeServiceActionResult(localizer, toolName, result)
	case string(config.AssistantToolNameServiceSelfHealEnable), string(config.AssistantToolNameServiceSelfHealDisable):
		return finalizeSelfHeal(localizer, toolName, result)
	case string(OperationStackConfirm), string(OperationStackOrphan), string(OperationStackPropose):
		var resultPlan deletion.Plan
		if err := json.Unmarshal([]byte(result), &resultPlan); err != nil {
			return TerminalToolResult{}, err
		}
		reply := terminalText(localizer.Format("result.stack_"+resultPlan.Status, map[string]any{"Stack": resultPlan.Stack}))
		if resultPlan.Branch != "" {
			reply.Artifacts = gitPublicationArtifacts(resultPlan.Branch,
				resultPlan.BranchURL, resultPlan.PullRequestURL, resultPlan.PullRequestNumber)
			if resultPlan.LastError != "" {
				reply.Text += " " + localizer.Text("result.stack_pr_failed")
			}
		}
		return reply, nil
	case string(config.AssistantToolNameServiceImagePin):
		return finalizeImagePin(localizer, result)
	case string(config.AssistantToolNameCronJobStart):
		return finalizeCronJobStart(localizer, result)
	case string(config.AssistantToolNamePostmortemGenerate):
		return finalizePostmortemGeneration(result)
	default:
		return TerminalToolResult{}, fmt.Errorf("terminal formatter is not configured for tool %q", toolName)
	}
}

func finalizeCronJobStart(localizer *texts.Localizer, result string) (TerminalToolResult, error) {
	var launched tools.CronJobStartResult
	if err := json.Unmarshal([]byte(result), &launched); err != nil {
		return TerminalToolResult{}, fmt.Errorf("decode cron job start result: %w", err)
	}
	if strings.TrimSpace(launched.RunID) == "" {
		return TerminalToolResult{}, errors.New("cron job start result does not contain run_id")
	}
	if strings.TrimSpace(launched.Service) == "" {
		return TerminalToolResult{}, errors.New("cron job start result does not contain service")
	}
	key := "result.cron_job_started"
	if launched.Stack == "" {
		key = "result.cron_job_started_standalone"
	}
	return TerminalToolResult{
		Text:       localizer.Format(key, map[string]any{"Stack": launched.Stack, "Service": launched.Service}),
		Navigation: cronHistoryNavigation(launched.Stack, launched.Service, launched.RunID),
	}, nil
}

func finalizePostmortemGeneration(result string) (TerminalToolResult, error) {
	var generated domain.PostmortemGenerationResult
	if err := json.Unmarshal([]byte(result), &generated); err != nil {
		return TerminalToolResult{}, fmt.Errorf("decode postmortem generation result: %w", err)
	}
	if generated.AnswerSequence < 0 {
		return TerminalToolResult{}, errors.New("postmortem generation result does not contain answer sequence")
	}
	if generated.Artifact.Type != domain.ArtifactTypePostmortem || generated.Artifact.ID == "" {
		return TerminalToolResult{}, errors.New("postmortem generation result does not contain artifact")
	}
	sequence := generated.AnswerSequence
	return TerminalToolResult{
		Text: generated.Answer, Artifacts: []domain.Artifact{generated.Artifact},
		PersistedReplySequence: &sequence,
	}, nil
}

func finalizeImagePin(localizer *texts.Localizer, result string) (TerminalToolResult, error) {
	var update imagepin.Result
	if err := json.Unmarshal([]byte(result), &update); err != nil {
		return TerminalToolResult{}, fmt.Errorf("decode image pin proposal: %w", err)
	}
	if update.AlreadyPinned {
		return terminalText(localizer.Text("result.image_pin_unchanged")), nil
	}
	if update.Branch == "" {
		return TerminalToolResult{}, errors.New("image pin proposal must contain the branch name")
	}
	answer := localizer.Text("result.image_pin")
	if update.PullRequestFailed {
		answer += " " + pullRequestFailureText(localizer, "result.image_pin_pr_failed", update.PullRequestError)
	}
	return TerminalToolResult{
		Text: answer,
		Artifacts: gitPublicationArtifacts(
			update.Branch, update.BranchURL, update.PullRequestURL, update.PullRequestNumber,
		),
	}, nil
}

func finalizeSelfHeal(localizer *texts.Localizer, toolName, result string) (TerminalToolResult, error) {
	var update selfheal.Result
	if err := json.Unmarshal([]byte(result), &update); err != nil {
		return TerminalToolResult{}, fmt.Errorf("decode self-heal proposal: %w", err)
	}
	if update.AlreadyEnabled != "" {
		return terminalText(localizer.Text("result.self_heal_unchanged")), nil
	}
	if update.AlreadyDisabled != "" {
		return terminalText(localizer.Format("result.self_heal_disable_unchanged", map[string]any{
			"Source": localizer.Text("policy.source_" + update.AlreadyDisabled),
		})), nil
	}
	if update.Branch == "" {
		return TerminalToolResult{}, errors.New("self-heal proposal must contain the branch name")
	}
	message := "result.self_heal"
	if toolName == string(config.AssistantToolNameServiceSelfHealDisable) {
		message = "result.self_heal_disable"
	}
	answer := localizer.Text(message)
	if update.PullRequestFailed {
		answer += " " + pullRequestFailureText(localizer, "result.self_heal_pr_failed", update.PullRequestError)
	}
	return TerminalToolResult{
		Text: answer,
		Artifacts: gitPublicationArtifacts(
			update.Branch, update.BranchURL, update.PullRequestURL, update.PullRequestNumber,
		),
	}, nil
}

func pullRequestFailureText(localizer *texts.Localizer, message, diagnostic string) string {
	result := localizer.Text(message)
	if diagnostic = strings.TrimSpace(diagnostic); diagnostic != "" {
		result += " " + localizer.Format("result.pull_request_failure_reason", map[string]any{
			"Error": diagnostic,
		})
	}
	return result
}

func gitPublicationArtifacts(branch, branchURL, pullRequestURL string, pullRequestNumber int) []domain.Artifact {
	var artifacts []domain.Artifact
	if pullRequestURL != "" {
		label := "Pull request"
		if pullRequestNumber > 0 {
			label = fmt.Sprintf("PR #%d", pullRequestNumber)
		}
		artifacts = append(artifacts, domain.Artifact{
			ID: uuid.NewString(), Type: domain.ArtifactTypePullRequest, Label: label, URL: pullRequestURL,
		})
	}
	return append(artifacts, domain.Artifact{
		ID: uuid.NewString(), Type: domain.ArtifactTypeGitBranch, Label: branch, URL: branchURL,
	})
}

func terminalText(text string) TerminalToolResult { return TerminalToolResult{Text: text} }

func finalizeSyncToolResult(localizer *texts.Localizer, result string) (TerminalToolResult, error) {
	var syncResult struct {
		Queued bool `json:"queued"`
	}
	if err := json.Unmarshal([]byte(result), &syncResult); err != nil {
		return TerminalToolResult{}, fmt.Errorf("decode terminal sync result: %w", err)
	}
	if !syncResult.Queued {
		return terminalText(localizer.Text("result.sync_pending")), nil
	}
	return terminalText(localizer.Text("result.sync_queued")), nil
}

func finalizeServiceActionResult(localizer *texts.Localizer, toolName, result string) (TerminalToolResult, error) {
	var actionResult tools.ServiceActionResult
	if err := json.Unmarshal([]byte(result), &actionResult); err != nil {
		return TerminalToolResult{}, fmt.Errorf("decode terminal tool result: %w", err)
	}
	if strings.TrimSpace(actionResult.Stack) == "" {
		return TerminalToolResult{}, errors.New("terminal tool result does not contain stack")
	}
	if strings.TrimSpace(actionResult.Service) == "" {
		return TerminalToolResult{}, errors.New("terminal tool result does not contain service")
	}

	id := "result.restart"
	if toolName == string(config.AssistantToolNameServiceReplicasSet) {
		id = "result.replicas"
	}
	answer := localizer.Format(id, map[string]any{
		"Stack": actionResult.Stack, "Service": actionResult.Service, "Count": actionResult.Replicas,
	})
	switch warning := strings.TrimSpace(actionResult.Warning); warning {
	case tools.ServiceActionWarningAuditEventNotPersisted:
		answer += " " + localizer.Text("result.audit_event_not_persisted")
	case "":
	default:
		answer += " " + localizer.Format("result.warning", map[string]any{"Warning": warning})
	}
	return terminalText(answer), nil
}

func finalizePauseToolResult(localizer *texts.Localizer, toolName, result string) (TerminalToolResult, error) {
	var pauseResult struct {
		Scope   syncpause.Scope `json:"scope"`
		Stack   string          `json:"stack"`
		Service string          `json:"service"`
		Changed *bool           `json:"changed"`
	}
	if err := json.Unmarshal([]byte(result), &pauseResult); err != nil {
		return TerminalToolResult{}, fmt.Errorf("decode Pause Sync result: %w", err)
	}
	if pauseResult.Changed != nil && !*pauseResult.Changed {
		return terminalText(localizer.Text("result.pause_unchanged")), nil
	}
	data := map[string]any{"Stack": pauseResult.Stack, "Service": pauseResult.Service}
	scope := string(syncpause.ScopeStack)
	if pauseResult.Scope == syncpause.ScopeService {
		scope = string(syncpause.ScopeService)
	}
	if toolName == string(config.AssistantToolNameSyncPauseSet) {
		return terminalText(localizer.Format("result.pause_"+scope+"_set", data)), nil
	}
	return terminalText(localizer.Format("result.pause_"+scope+"_removed", data)), nil
}
