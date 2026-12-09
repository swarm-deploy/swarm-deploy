package assistant

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
)

const maxToolRoundsPlaceholder = "{{max_tool_rounds}}"
const replyLanguagePlaceholder = "{{reply_language}}"

const customPromptHeading = "\n\nProject-specific instructions:\n"

//go:embed prompts/base.md
var basePrompt string

//go:embed prompts/response.md
var responsePrompt string

func buildSystemPrompt(customPrompt, catalogPrompt, replyLanguage string, rounds int) string {
	base := basePrompt
	prompt := strings.ReplaceAll(
		strings.TrimSpace(base), maxToolRoundsPlaceholder, strconv.Itoa(rounds),
	)
	prompt = strings.ReplaceAll(prompt, replyLanguagePlaceholder, replyLanguage)
	if catalogPrompt = strings.TrimSpace(catalogPrompt); catalogPrompt != "" {
		prompt = fmt.Sprintf("%s\n\n%s", prompt, catalogPrompt)
	}

	return prompt + customPromptSuffix(customPrompt)
}

func customPromptSuffix(customPrompt string) string {
	customPrompt = strings.TrimSpace(customPrompt)
	if customPrompt == "" {
		return ""
	}
	return customPromptHeading + customPrompt
}

func readOnlySystemPrompt(prompt string) string {
	lines := strings.Split(prompt, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "- Ask for explicit confirmation") {
			lines[i] = "- Never ask for confirmation or a more precise target for a mutation: this chat cannot change state."
		}
		if strings.HasPrefix(line, "Short service references:") {
			lines[i] = "For read-only inspection resolve ambiguous service names before scoped reads. " +
				"For requests to change state refuse immediately; target ambiguity is irrelevant."
		}
		lines[i] = strings.ReplaceAll(lines[i], "Use operation_prepare for mutations; confirmation remains mandatory.",
			"Mutations are unavailable in this read-only chat.")
	}
	return "Runtime access: this chat is READ-ONLY. You cannot change runtime or GitOps state. " +
		"If the user explicitly requests a supported change, call operation_blocked with its operation type; " +
		"the backend returns the refusal. " +
		"Do not ask which target, do not claim preparation, do not offer to proceed after confirmation. " +
		"Example: 'restart cache' or 'increase worker replicas' -> 'This read-only chat cannot change runtime state.' " +
		"A later 'yes' cannot grant write access. Read-only inspection remains available.\n\n" + strings.Join(lines, "\n")
}
