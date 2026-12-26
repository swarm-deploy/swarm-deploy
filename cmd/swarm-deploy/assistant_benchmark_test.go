package main

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/infrastructure/repository"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
)

// BenchmarkDeploymentWithAssistantWrites pairs each deployment lifecycle with one concurrent
// history write. The latency percentiles measure only deployment persistence, without Docker or LLM calls.
func BenchmarkDeploymentWithAssistantWrites(b *testing.B) {
	for _, mode := range []string{"shared", "dedicated"} {
		b.Run(mode, func(b *testing.B) {
			ctx := b.Context()
			dir := b.TempDir()
			path := ""
			if mode == "dedicated" {
				path = filepath.Join(dir, "assistant.sqlite")
			}
			dbs, err := storage.OpenSQLiteDatabases(ctx, dir, "", path, true)
			require.NoError(b, err)
			b.Cleanup(func() { require.NoError(b, dbs.Close()) })
			lifecycle := deploymentcontroller.NewService(dbs.Default, dispatcher.NewOutboxDispatcher(outbox.New(dbs.Default)))
			history := repository.NewConversationHistoryRepository(dbs.Assistant)
			turn := domain.Turn{Role: "user", Content: strings.Repeat("x", 4096)}
			chats := make(chan string)
			done := make(chan error, 1)
			go func() {
				for id := range chats {
					_, saveErr := history.SaveTurns(ctx, id, domain.SaveOptions{}, domain.TokenUsage{}, turn)
					done <- saveErr
				}
			}()
			defer close(chats)
			var durations []time.Duration
			for b.Loop() {
				id := strconv.Itoa(len(durations))
				desired := compose.File{Compose: compose.Compose{Services: []compose.Service{{Name: "api", Image: "api:" + id}}}}
				chats <- id
				start := time.Now()
				attempt, startErr := lifecycle.StartIfChanged(ctx, "app", id, desired, true)
				if startErr != nil {
					b.Fatal(startErr)
				}
				err = lifecycle.Complete(ctx, attempt.ID, deploymentcontroller.Completion{Outcome: deploymentcontroller.CompletionSucceeded})
				durations = append(durations, time.Since(start))
				require.NoError(b, err)
				require.NoError(b, <-done)
			}
			slices.Sort(durations)
			for _, percentile := range []int{50, 95, 99} {
				d := durations[(len(durations)-1)*percentile/100]
				b.ReportMetric(float64(d.Microseconds()), "p"+strconv.Itoa(percentile)+"-us/deploy")
			}
		})
	}
}
