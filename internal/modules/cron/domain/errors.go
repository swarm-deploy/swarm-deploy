package domain

import "errors"

var (
	// ErrUnavailable indicates that the controller cannot serve the request.
	ErrUnavailable = errors.New("cron controller unavailable")
	// ErrNotFound indicates that the requested job, run, or task does not exist.
	ErrNotFound = errors.New("cron record not found")
	// ErrConflict indicates that current state or a previous operation prevents the request.
	ErrConflict = errors.New("cron operation conflicts with current state")
	// ErrInvalidArgument indicates invalid input.
	ErrInvalidArgument = errors.New("invalid cron request")
	// ErrUnprocessable indicates that the controller cannot accept the service specification.
	ErrUnprocessable = errors.New("cron operation cannot be processed")
)

// OperationError preserves a controller's structured rejection.
type OperationError struct {
	// Kind is the category matched by errors.Is.
	Kind error
	// Message is the controller's explanation.
	Message string
	// Reason is the controller's stable machine-readable reason.
	Reason string
	// BlockingRunID identifies the current slot owner, when supplied.
	BlockingRunID string
}

func (e *OperationError) Error() string { return e.Message }

// Unwrap exposes the error category.
func (e *OperationError) Unwrap() error { return e.Kind }
