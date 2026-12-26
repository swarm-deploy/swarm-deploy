package domain

import "context"

type commitGuardKey struct{}

// WithCommitGuard coordinates user cancellation with irreversible work in a chat run.
func WithCommitGuard(ctx context.Context, begin func() bool) context.Context {
	return context.WithValue(ctx, commitGuardKey{}, begin)
}

// BeginCommit closes the cancellation window before a confirmed operation or
// a durable reply. Standalone operations have no chat run to coordinate with.
func BeginCommit(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if begin, ok := ctx.Value(commitGuardKey{}).(func() bool); ok && !begin() {
		return context.Canceled
	}
	return nil
}
