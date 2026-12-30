package server

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/whisperwell/internal/events"
)

// runLive runs live events until the test ends.
func runLive(t *testing.T, db *pgxpool.Pool) *events.Service {
	t.Helper()
	live := &events.Service{DB: db}
	ctx, stop := context.WithCancel(context.WithoutCancel(t.Context()))
	ended := make(chan struct{})
	go func() { live.Run(ctx); close(ended) }()
	t.Cleanup(func() { stop(); <-ended })
	return live
}
