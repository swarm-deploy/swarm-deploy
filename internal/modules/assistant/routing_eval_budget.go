package assistant

import (
	"encoding/json/v2"
	"fmt"
	"os"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/llm"
)

const (
	routingEvalBudgetFileName       = "routing-eval-budget-b3.json"
	routingEvalCallBudget           = 40_000
	routingEvalInputBudget    int64 = 166_666_666
	routingEvalOutputBudget   int64 = 41_666_666
	routingEvalDollarBudget         = 25.00
	// AWS eu-north-1 Mantle standard rates, verified in the public price list on 2026-12-05.
	routingEvalPricingUnit     = 1_000_000
	routingEvalInputRate       = 0.15
	routingEvalOutputRate      = 0.60
	routingEvalRequestOverhead = 4096
)

type routingEvalBudget struct {
	// Calls counts dispatched requests, including failures.
	Calls int `json:"calls"`
	// InputTokens includes conservative reservations for unmetered requests.
	InputTokens int64 `json:"input_tokens"`
	// OutputTokens includes conservative reservations for unmetered requests.
	OutputTokens int64 `json:"output_tokens"`
	// EstimatedUSD uses the verified standard rates, not account billing data.
	EstimatedUSD float64 `json:"estimated_usd"`
}

func readRoutingEvalBudget(path string) (routingEvalBudget, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return routingEvalBudget{}, nil
	}
	if err != nil {
		return routingEvalBudget{}, err
	}
	var budget routingEvalBudget
	if err = json.Unmarshal(data, &budget); err != nil {
		return budget, err
	}
	return budget, nil
}

func (b routingEvalBudget) save(path string) error {
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if err = os.WriteFile(path+".tmp", data, 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func (b *routingEvalBudget) add(input, output int64) {
	b.InputTokens += input
	b.OutputTokens += output
	b.EstimatedUSD = (float64(b.InputTokens)*routingEvalInputRate +
		float64(b.OutputTokens)*routingEvalOutputRate) / routingEvalPricingUnit
}

// Reserve conservatively before sending: one token per serialized byte plus framing overhead.
// A crash or unmetered provider error retains the reservation rather than resetting paid usage.
func (b routingEvalBudget) reserve(request llm.CompletionRequest) (routingEvalBudget, int64, error) {
	encoded, err := json.Marshal(request)
	if err != nil {
		return b, 0, err
	}
	input := int64(len(encoded) + routingEvalRequestOverhead)
	b.Calls++
	b.add(input, int64(request.MaxTokens))
	if request.MaxTokens <= 0 || b.Calls > routingEvalCallBudget || b.InputTokens > routingEvalInputBudget ||
		b.OutputTokens > routingEvalOutputBudget || b.EstimatedUSD > routingEvalDollarBudget {
		return b, input, fmt.Errorf("routing evaluation budget exhausted; no provider request sent")
	}
	return b, input, nil
}
