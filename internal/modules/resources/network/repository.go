package network

import (
	"context"
	"errors"
)

//go:generate go run -mod=mod go.uber.org/mock/mockgen -source=$GOFILE -destination=mocks.go -package=network

// ErrNotFound indicates that a network is absent from the observed snapshot.
var ErrNotFound = errors.New("network not found")

// Filter selects observed networks.
type Filter struct {
	// Stacks contains exact stack names combined with OR.
	Stacks []string
}

// Repository persists and queries the complete observed network snapshot.
type Repository interface {
	// ReadAll returns observed networks matching the filter.
	ReadAll(context.Context, Filter) ([]Info, error)
	// Find returns an observed network by exact identifier or name.
	Find(context.Context, string) (Info, error)
	// ReplaceSnapshot atomically replaces the complete observed snapshot.
	ReplaceSnapshot(context.Context, []Info) error
}
