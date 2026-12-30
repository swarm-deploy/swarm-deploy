package chat

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/application/engine"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
)

const tlsCheckTool = string(config.AssistantToolNameTLSCertificateCheck)

func TestTLSCertificateCheckThroughChat(t *testing.T) {
	const address = "cluster.invalid:65536"
	const args = `{"host":"cluster.invalid","port":65536}`
	tests := []struct {
		name, message, wantToolResult string
		allowedTools                  []string
		wantTLS                       bool
	}{
		{
			name:           "default tools",
			message:        fmt.Sprintf("Когда истекает TLS-сертификат %s?", address),
			wantToolResult: "port must be between 1 and 65535",
			wantTLS:        true,
		},
		{
			name:           "allowlist includes TLS",
			message:        fmt.Sprintf("Why does TLS certificate validation fail on %s?", address),
			allowedTools:   []string{tlsCheckTool},
			wantToolResult: "port must be between 1 and 65535",
			wantTLS:        true,
		},
		{
			name:           "allowlist excludes TLS",
			message:        fmt.Sprintf("Check the TLS certificate on %s", address),
			allowedTools:   []string{"date"},
			wantToolResult: "tool schema is not loaded",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests := make(chan domain.CompletionRequest, 4)
			model := scriptedModel(t, func(ctx context.Context, req domain.CompletionRequest) (domain.CompletionResponse, error) {
				requests <- req

				if !tt.wantTLS {
					if len(requests) == 1 {
						return chatResponse("", []domain.ModelToolCall{modelToolCall("tls-call", tlsCheckTool, args)})
					}
					return chatResponse("done", nil)
				}
				switch len(requests) {
				case 1:
					return chatResponse("", []domain.ModelToolCall{
						modelToolCall("load-tls", engine.ToolLoadToolName, `{"names":["`+tlsCheckTool+`"]}`),
					})
				case 2:
					call := modelToolCall("tls-call", tlsCheckTool, args)
					return chatResponse("", []domain.ModelToolCall{call})
				case 3:
					return chatResponse("done", nil)
				default:
					return domain.CompletionResponse{}, fmt.Errorf("unexpected model request")
				}
			})

			spec := config.Spec{Assistant: config.AssistantSpec{Tools: tt.allowedTools}}
			service := newConfigurationChatService(t, model, spec, nil)
			response := service.Chat(t.Context(), domain.ChatRequest{Message: tt.message, WaitTimeoutMS: 5000})
			require.Equal(t, domain.StatusCompleted, response.Status, response)
			expectedRequests := 2
			if tt.wantTLS {
				expectedRequests = 3
			}
			require.Len(t, requests, expectedRequests)
			initial := <-requests
			assert.True(t, requestContains(initial, tt.message))
			if tt.wantTLS {
				generation := <-requests
				assert.Contains(t, capturedToolNames(generation), tlsCheckTool)
				assert.NotContains(t, capturedToolNames(generation), "dns_name_resolve")
			} else {
				assert.NotContains(t, capturedToolNames(initial), tlsCheckTool)
			}
			result := messageForToolCall(<-requests, "tls-call")
			assert.Contains(t, result, tt.wantToolResult)
		})
	}
}
