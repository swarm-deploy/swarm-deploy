package llm

import "context"

// Embedder produces vector embeddings for model inputs.
type Embedder interface {
	// Embed returns vectors in input order and any usage reported on error.
	Embed(ctx context.Context, model string, inputs []string) (vectors [][]float64, usage Usage, err error)
}

// Usage contains token consumption reported by a model provider.
type Usage struct {
	// InputTokens is the number of input or prompt tokens.
	InputTokens int64
	// OutputTokens is the number of generated tokens.
	OutputTokens int64
	// TotalTokens is the total number of tokens reported by the provider.
	TotalTokens int64
}
