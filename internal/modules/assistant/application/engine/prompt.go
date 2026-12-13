package engine

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
)

const (
	maxToolRoundsPlaceholder = "{{max_tool_rounds}}"
	replyLanguagePlaceholder = "{{reply_language}}"
	accessPolicyPlaceholder  = "{{access_policy}}"
	customPromptHeading      = "\n\nProject-specific instructions:\n"
)

const (
	writableAccessPolicy = "- State-changing operations are never executed directly. " +
		"Call `operation_prepare` alone with the operation type and target; " +
		"the backend handles target validation and explicit user confirmation.\n" +
		"- Never claim an operation succeeded until a confirmed tool result reports success."
	readOnlyAccessPolicy = "- **READ-ONLY CHAT:** You cannot change runtime or GitOps state. " +
		"`operation_prepare` is unavailable.\n" +
		"- If the user explicitly asks to perform a supported mutation " +
		"(restart, scale, sync, pause, self-heal, pin image, start cron job), immediately call `operation_blocked` " +
		"with its operation type. Do not ask for target clarification or confirmation; " +
		"a later 'yes' cannot grant write access."
)

//go:embed prompts/base.md
var basePrompt string

func buildSystemPrompt(customPrompt, catalogPrompt, replyLanguage string, rounds int, readOnly bool) string {
	policy := writableAccessPolicy
	if readOnly {
		policy = readOnlyAccessPolicy
	}
	prompt := strings.TrimSpace(basePrompt)
	prompt = strings.ReplaceAll(prompt, maxToolRoundsPlaceholder, strconv.Itoa(rounds))
	prompt = strings.ReplaceAll(prompt, replyLanguagePlaceholder, replyLanguage)
	prompt = strings.ReplaceAll(prompt, accessPolicyPlaceholder, policy)
	if catalogPrompt = strings.TrimSpace(catalogPrompt); catalogPrompt != "" {
		prompt = fmt.Sprintf("%s\n\n%s", prompt, catalogPrompt)
	}
	return prompt + CustomPromptSuffix(customPrompt)
}

// CustomPromptSuffix formats optional project-specific instructions appended to the system prompt.
func CustomPromptSuffix(customPrompt string) string {
	customPrompt = strings.TrimSpace(customPrompt)
	if customPrompt == "" {
		return ""
	}
	return customPromptHeading + customPrompt
}
