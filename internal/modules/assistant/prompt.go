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

//go:embed prompts/platform.md
var platformPrompt string

//go:embed prompts/services.md
var servicesPrompt string

//go:embed prompts/cluster.md
var clusterPrompt string

//go:embed prompts/deployments.md
var deploymentsPrompt string

//go:embed prompts/diagnostics.md
var diagnosticsPrompt string

//go:embed prompts/lookups.md
var lookupsPrompt string

func buildSystemPrompt(customPrompt, routePrompt, replyLanguage string, rounds int) string {
	base := basePrompt
	if experimentToolLoading && experimentOptimizedLoading {
		base = toolLoadingPrompt(base)
	}
	prompt := strings.ReplaceAll(
		strings.TrimSpace(base), maxToolRoundsPlaceholder, strconv.Itoa(rounds),
	)
	prompt = strings.ReplaceAll(prompt, replyLanguagePlaceholder, replyLanguage)
	if routePrompt = strings.TrimSpace(routePrompt); routePrompt != "" {
		prompt = fmt.Sprintf("%s\n\n%s", prompt, routePrompt)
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
