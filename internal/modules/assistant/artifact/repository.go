package artifact

import (
	"context"
	"errors"
)

const (
	// DefaultSearchLimit is the default compact artifact result count.
	DefaultSearchLimit = 20
	// MaxSearchLimit is the hard compact artifact result count.
	MaxSearchLimit = 50
)

// ErrInvalidCursor means an artifact list cursor is malformed or unsupported.
var ErrInvalidCursor = errors.New("invalid assistant artifact cursor")

// Repository reads the durable assistant artifact catalog.
type Repository interface {
	// List returns a stable newest-first artifact page.
	List(ctx context.Context, filter ListFilter) (Page, error)
	// Search returns compact matching artifacts ordered newest first.
	Search(ctx context.Context, filter SearchFilter) ([]Item, error)
}
