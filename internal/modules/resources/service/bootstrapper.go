package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application"
)

const bootstrapTimeout = 30 * time.Second

// Bootstrapper discovers the external service catalog once alongside workers and HTTP.
type Bootstrapper struct {
	catalog *application.Catalog
}

// NewBootstrapper creates a one-shot service catalog lifecycle adapter.
func NewBootstrapper(catalog *application.Catalog) *Bootstrapper {
	return &Bootstrapper{catalog: catalog}
}

// Run attempts one complete discovery and import within a single lifecycle-bound deadline.
func (b *Bootstrapper) Run(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, bootstrapTimeout)
	defer cancel()
	defer func() {
		if err := ctx.Err(); err != nil {
			slog.WarnContext(ctx, "[service-bootstrap] discovery cancelled; incomplete snapshot discarded",
				slog.Any("reason", err), slog.Duration("budget", bootstrapTimeout))
		}
	}()
	if ctx.Err() != nil {
		return
	}
	if err := b.catalog.ReplaceUnmanagedSnapshot(ctx); err != nil {
		// Docker errors may contain credentials or container data; do not log their text.
		slog.WarnContext(ctx, "[service-bootstrap] catalog import failed; retaining catalog")
	}
}
