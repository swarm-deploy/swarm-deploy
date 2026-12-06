package domain

import "context"

// NodeRepository provides context-aware node snapshot operations.
type NodeRepository interface {
	// ReadAll lists observed nodes.
	ReadAll(context.Context) ([]Node, error)
	// ReadByID returns one observed node, if present.
	ReadByID(context.Context, string) (Node, bool, error)
	// Lookup returns the node map.
	Lookup(context.Context) (map[string]Node, error)
	// ReplaceSnapshot persists the complete observed snapshot.
	ReplaceSnapshot(context.Context, []Node) error
	// ObserveIdentity records a node ID and reports whether it was first observed.
	ObserveIdentity(context.Context, string) (bool, error)
}
