package domain

import (
	"context"
	"errors"
)

// MaxStoredResolvedAlerts is the maximum number of retained resolved alerts across all kinds and resources.
const MaxStoredResolvedAlerts = 100

var (
	ErrAlertNotFound        = errors.New("alert not found")
	ErrAlertOpenedAtChanged = errors.New("alert opened at cannot be changed")
	ErrOpenAlertExists      = errors.New("open alert already exists for fingerprint")
)

// FindFilter identifies an incident by ID or fingerprint.
type FindFilter struct {
	// ID selects an incident by its identifier.
	ID string
	// Fingerprint identifies related occurrences across the incident lifecycle.
	Fingerprint string
	// Status restricts a fingerprint lookup to one lifecycle state.
	Status AlertStatus
}

// ListFilter selects incidents and controls result ordering and size.
type ListFilter struct {
	// ServiceName matches a service resource by name across stacks.
	ServiceName string
	// Status selects alerts in one lifecycle state; empty returns all alerts.
	Status AlertStatus
	// Kind selects alerts of one kind; empty returns every kind.
	Kind AlertKind
	// ResourceType selects alerts for one resource kind; empty returns every kind.
	ResourceType ResourceType
	// ResourceID selects alerts for one resource identifier; empty returns every resource.
	ResourceID string
	// DeploymentID selects alerts correlated with one desired-state deployment; empty returns every deployment.
	DeploymentID string
	// OrderByOpenedAt lists newest openings first instead of newest updates. Ties use ascending ID.
	OrderByOpenedAt bool
	// Limit caps List results. Zero means unlimited.
	Limit int
}

// Store persists alerts and maintains the open-alert uniqueness invariant.
type Store interface {
	// Create persists a new alert.
	Create(ctx context.Context, alert Alert) error
	// Update replaces an existing alert.
	Update(ctx context.Context, alert Alert) error
	// Find returns a unique incident or nil when absent. Multiple matches are an error.
	Find(ctx context.Context, filter FindFilter) (*Alert, error)
	// List returns alerts matching the filter.
	List(ctx context.Context, filter ListFilter) ([]Alert, error)
	// IncrementFailureStreak records another consecutive failure and returns the new count.
	IncrementFailureStreak(ctx context.Context, fingerprint string) (uint64, error)
	// ResetFailureStreak clears consecutive failures after recovery.
	ResetFailureStreak(ctx context.Context, fingerprint string) error
	// ResetFailureStreaksExcept clears stack counters for resources absent from the desired configuration.
	ResetFailureStreaksExcept(ctx context.Context, fingerprints []string) error
}
