package operations

import (
	"context"
	"encoding/json/v2"
	"log/slog"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/texts"
	servicedomain "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
)

const (
	targetResolverMaxTokens          = 256
	targetResolverReasoningMaxTokens = 1024
	targetStatusAmbiguous            = "ambiguous"
)

type serviceTargetResolver struct {
	texts           *texts.Localizer
	modelName       string
	reasoningEffort string
	chat            domain.Completer
	store           ServiceStore
}

func newServiceTargetResolver(
	localizer *texts.Localizer,
	modelName string,
	reasoningEffort string,
	chat domain.Completer,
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
) (serviceResolution, domain.TokenUsage, error) {
	services, err := r.store.List(ctx, servicedomain.ListFilter{})
	if err != nil {
		return serviceResolution{}, domain.TokenUsage{}, err
	}
	resolution, usage := r.resolveFromServices(ctx, services, target)
	return resolution, usage, nil
}

type serviceResolution struct {
	stack     string
	service   string
	message   string
	selection *domain.Selection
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
		selection: ServiceTargetSelection(targets),
		ambiguous: true,
	}
}

// ServiceTargetSelection converts qualified service targets into structured single-choice reply options.
func ServiceTargetSelection(targets []string) *domain.Selection {
	options := make([]domain.SelectionOption, 0, len(targets))
	for _, target := range targets {
		stack, service, ok := strings.Cut(target, "/")
		option := domain.SelectionOption{Label: target, Value: target}
		if ok {
			option.Label = service
			option.Description = stack
		}
		options = append(options, option)
	}
	return &domain.Selection{Options: options}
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
) (serviceResolution, domain.TokenUsage) {
	deterministic := r.resolveDeterministic(services, target)
	if deterministic.ok || deterministic.ambiguous || strings.TrimSpace(target) == "" || len(services) == 0 {
		return deterministic, domain.TokenUsage{}
	}

	maxTokens := targetResolverMaxTokens
	if r.reasoningEffort != "" {
		maxTokens = targetResolverReasoningMaxTokens
	}
	candidates := servicedomain.QualifiedNames(services)
	completion, err := r.chat.Complete(ctx, domain.CompletionRequest{
		Model:           r.modelName,
		Temperature:     0,
		MaxTokens:       maxTokens,
		ReasoningEffort: r.reasoningEffort,
		Messages: []domain.ModelMessage{
			{Role: "system", Content: targetResolverSystemPrompt},
			{
				Role:    "user",
				Content: "Target: " + strings.TrimSpace(target) + "\nCandidates:\n" + strings.Join(candidates, "\n"),
			},
		},
	})
	if err != nil {
		slog.WarnContext(ctx, "[assistant] service target resolver fallback failed", slog.Any("err", err))
		return deterministic, completion.Usage
	}
	if completion.FinishReason == "length" && strings.TrimSpace(completion.Content) == "" {
		slog.WarnContext(ctx, "[assistant] service target resolver truncated before JSON output")
		return deterministic, completion.Usage
	}

	resolution := r.validateDecision(services, completion.Content)
	if resolution.ok || resolution.message != "" {
		return resolution, completion.Usage
	}
	return deterministic, completion.Usage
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
