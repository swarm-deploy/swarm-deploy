package assistant

import (
	"encoding/json/v2"
	"errors"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
)

const finalAnswerName = "final_answer"

func validateAnswerCompletion(completion llm.CompletionResponse) error {
	if strings.TrimSpace(completion.Refusal) != "" {
		return errors.New("chat completion refused by model")
	}
	if completion.FinishReason == "length" {
		return errors.New("chat completion truncated before completing response")
	}
	return nil
}

// This is an output contract, not an executable or loadable operational tool.
func finalAnswerDefinition(replyLanguage string) llm.Tool {
	return llm.Tool{
		Name: finalAnswerName,
		Description: "Finish the request and present the answer after completing all necessary investigation. " +
			"Call this alone, never together with another tool. It does not execute any operation. " + replyLanguage,
		ParametersJSONSchema: map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"summary", "details"},
			"properties": map[string]any{
				"summary": map[string]any{
					"type": "string",
					"description": "The main finding answering the user in 1-3 short sentences, in plain language. " +
						"State missing evidence when it limits the conclusion. " +
						"Do not list raw tool fields or merely announce the details.",
				},
				"details": map[string]any{
					"type": "string",
					"description": "Supporting facts and all details explicitly requested by the user, in Markdown. " +
						"Preserve complete specifications and exact diagnostic codes when requested. " +
						"Empty when the summary is sufficient.",
				},
			},
		},
	}
}

func structuredFinalAnswer(calls []llm.ToolCall) (string, bool, error) {
	for _, call := range calls {
		if call.Name != finalAnswerName {
			continue
		}
		if len(calls) != 1 {
			return "", true, errors.New("chat completion mixed final answer with other tool calls")
		}
		var answer struct {
			Summary *string `json:"summary"`
			Details *string `json:"details"`
		}
		if err := json.Unmarshal([]byte(call.Arguments), &answer, json.RejectUnknownMembers(true)); err != nil {
			return "", true, errors.New("chat completion returned invalid final answer JSON")
		}
		if answer.Summary == nil || answer.Details == nil || strings.TrimSpace(*answer.Summary) == "" {
			return "", true, errors.New("chat completion final answer requires summary and details")
		}
		text := strings.TrimSpace(*answer.Summary)
		if details := strings.TrimSpace(*answer.Details); details != "" {
			text += "\n\n" + details
		}
		return text, true, nil
	}
	return "", false, nil
}
