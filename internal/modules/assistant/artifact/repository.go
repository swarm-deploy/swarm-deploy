package artifact

import "context"

// Repository reads the durable assistant artifact catalog.
type Repository interface {
	// List returns a stable newest-first artifact page.
	List(ctx context.Context, filter ListFilter) (Page, error)
	// Search returns compact matching artifacts ordered newest first.
	Search(ctx context.Context, filter SearchFilter) ([]Item, error)
}
