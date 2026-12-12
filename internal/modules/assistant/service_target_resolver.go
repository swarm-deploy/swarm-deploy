package assistant

import (
	"context"
	"encoding/json/v2"
	"log/slog"
	"slices"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/conversation"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

const (
	targetResolverMaxTokens          = 256
	targetResolverReasoningMaxTokens = 1024
)

type serviceTargetResolver struct {
	texts           *texts.Localizer
	modelName       string
	reasoningEffort string
	chat            llm.Completer
	store           ServiceStore
}

func newServiceTargetResolver(
	localizer *texts.Localizer,
	modelName string,
	reasoningEffort string,
	chat llm.Completer,
	store ServiceStore,
) *serviceTargetResolver {
	return &serviceTargetResolver{
		texts:           localizer,
		modelName:       modelName,
		reasoningEffort: reasoningEffort,
		chat:            chat,
		store:           store,
	}
}

func (r *serviceTargetResolver) resolve(
	ctx context.Context,
	target string,
) (serviceResolution, conversation.TokenUsage, error) {
	services, err := r.store.ReadAll(ctx)
	if err != nil {
		return serviceResolution{}, conversation.TokenUsage{}, err
	}
	resolution, usage := r.resolveFromServices(ctx, services, target)
	return resolution, usage, nil
}

type serviceResolution struct {
	stack     string
	service   string
	message   string
	selection *conversation.Selection
	ambiguous bool
	ok        bool
}

func (r *serviceTargetResolver) resolveDeterministic(
	services []servicedomain.Info,
	target string,
) serviceResolution {
	target = strings.TrimSpace(target)
	if target == "" {
		return serviceResolution{message: r.texts.Text("operation.ask_target")}
	}

	matches := servicedomain.MatchServiceTarget(services, target)
	switch len(matches) {
	case 0:
		return serviceResolution{
			message: r.texts.Format("operation.target_not_found", map[string]any{"Target": target}),
		}
	case 1:
		return resolvedService(matches[0])
	default:
		return r.ambiguousResolution(servicedomain.QualifiedNames(matches))
	}
}

func resolvedService(item servicedomain.Info) serviceResolution {
	return serviceResolution{stack: item.Stack, service: item.Name, ok: true}
}

func (r *serviceTargetResolver) ambiguousResolution(targets []string) serviceResolution {
	return serviceResolution{
		message:   r.texts.Text("operation.ambiguous_target"),
		selection: serviceTargetSelection(targets),
		ambiguous: true,
	}
}

func serviceTargetSelection(targets []string) *conversation.Selection {
	options := make([]conversation.SelectionOption, 0, len(targets))
	for _, target := range targets {
		stack, service, ok := strings.Cut(target, "/")
		option := conversation.SelectionOption{Label: target, Value: target}
		if ok {
			option.Label = service
			option.Description = stack
		}
		options = append(options, option)
	}
	return &conversation.Selection{Options: options}
}

const (
	minAmbiguousSelectionTargets = 2
	targetStatusAmbiguous        = "ambiguous"
)

func readOnlyAmbiguousSelection(results []toolExecutionResult) *conversation.Selection {
	if len(results) != 1 {
		return nil
	}
	last := results[0]
	if len(last.ambiguousTargets) >= minAmbiguousSelectionTargets {
		return serviceTargetSelection(last.ambiguousTargets)
	}
	if last.toolName != targetResolveToolName || !last.success {
		return nil
	}
	targets := parseAmbiguousTargetResolve(last.content)
	if len(targets) < minAmbiguousSelectionTargets {
		return nil
	}
	return serviceTargetSelection(targets)
}

func parseAmbiguousTargetResolve(raw string) []string {
	var payload struct {
		Status     string `json:"status"`
		Candidates []struct {
			Stack    string `json:"stack"`
			Service  string `json:"service"`
			FullName string `json:"full_name"`
		} `json:"candidates"`
	}
	if json.Unmarshal([]byte(raw), &payload) != nil || payload.Status != targetStatusAmbiguous {
		return nil
	}
	targets := make([]string, 0, len(payload.Candidates))
	for _, item := range payload.Candidates {
		target := formatCandidateTarget(item.Stack, item.Service, item.FullName)
		if target != "" && !slices.Contains(targets, target) {
			targets = append(targets, target)
		}
	}
	return targets
}

func formatCandidateTarget(stack, service, fullName string) string {
	stack = strings.TrimSpace(stack)
	service = strings.TrimSpace(service)
	if stack != "" && service != "" {
		return stack + "/" + service
	}
	if service != "" {
		return service
	}
	return strings.TrimSpace(fullName)
}

type targetResolverDecision struct {
	Status     string   `json:"status"`
	Candidate  string   `json:"candidate,omitempty"`
	Candidates []string `json:"candidates,omitempty"`
}

func (r *serviceTargetResolver) resolveFromServices(
	ctx context.Context,
	services []servicedomain.Info,
	target string,
) (serviceResolution, conversation.TokenUsage) {
	deterministic := r.resolveDeterministic(services, target)
	if deterministic.ok || deterministic.ambiguous || strings.TrimSpace(target) == "" || len(services) == 0 {
		return deterministic, conversation.TokenUsage{}
	}

	maxTokens := targetResolverMaxTokens
	if r.reasoningEffort != "" {
		maxTokens = targetResolverReasoningMaxTokens
	}
	candidates := servicedomain.QualifiedNames(services)
	completion, err := r.chat.Complete(ctx, llm.CompletionRequest{
		Model:           r.modelName,
		Temperature:     0,
		MaxTokens:       maxTokens,
		ReasoningEffort: r.reasoningEffort,
		Messages: []llm.Message{
			{Role: "system", Content: targetResolverSystemPrompt},
			{
				Role:    "user",
				Content: "Target: " + strings.TrimSpace(target) + "\nCandidates:\n" + strings.Join(candidates, "\n"),
			},
		},
	})
	if err != nil {
		slog.WarnContext(ctx, "[assistant] service target resolver fallback failed", slog.Any("err", err))
		return deterministic, conversation.TokenUsageFromLLM(completion.Usage)
	}
	if completion.FinishReason == "length" && strings.TrimSpace(completion.Content) == "" {
		slog.WarnContext(ctx, "[assistant] service target resolver truncated before JSON output")
		return deterministic, conversation.TokenUsageFromLLM(completion.Usage)
	}

	resolution := r.validateDecision(services, completion.Content)
	if resolution.ok || resolution.message != "" {
		return resolution, conversation.TokenUsageFromLLM(completion.Usage)
	}
	return deterministic, conversation.TokenUsageFromLLM(completion.Usage)
}

func (r *serviceTargetResolver) validateDecision(
	services []servicedomain.Info,
	content string,
) serviceResolution {
	var decision targetResolverDecision
	if err := json.Unmarshal([]byte(strings.TrimSpace(content)), &decision); err != nil {
		return serviceResolution{}
	}
	switch strings.ToLower(strings.TrimSpace(decision.Status)) {
	case "exact":
		for _, item := range services {
			if strings.EqualFold(item.QualifiedName(), strings.TrimSpace(decision.Candidate)) {
				return resolvedService(item)
			}
		}
	case targetStatusAmbiguous:
		matches := targetResolverMatches(services, decision.Candidates)
		if len(matches) > 1 {
			return r.ambiguousResolution(servicedomain.QualifiedNames(matches))
		}
	case "not_found":
		return serviceResolution{}
	}
	return serviceResolution{}
}

func targetResolverMatches(services []servicedomain.Info, candidates []string) []servicedomain.Info {
	matches := make([]servicedomain.Info, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		for _, item := range services {
			canonical := item.QualifiedName()
			if !strings.EqualFold(canonical, strings.TrimSpace(candidate)) {
				continue
			}
			if _, ok := seen[canonical]; ok {
				continue
			}
			seen[canonical] = struct{}{}
			matches = append(matches, item)
		}
	}
	return matches
}

const targetResolverSystemPrompt = `Resolve one Docker Swarm service target against the provided candidates.
Return compact JSON only, using one form:
{"status":"exact","candidate":"stack/service"}
{"status":"ambiguous","candidates":["stack/service"]}
{"status":"not_found"}
Candidate values must be copied exactly from the provided list. Do not use tools or outside knowledge.`
