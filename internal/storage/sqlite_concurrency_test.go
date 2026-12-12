package storage

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSQLiteQueuesWritersWithoutBlockingReaders(t *testing.T) {
	db, err := OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err = db.Exec(ctx, "CREATE TABLE entries (id TEXT PRIMARY KEY)")
	require.NoError(t, err)
	_, err = db.Exec(ctx, "INSERT INTO entries VALUES ('committed')")
	require.NoError(t, err)

	results := make(chan error, 2)
	require.NoError(t, db.WithinTransaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "INSERT INTO entries VALUES ('pending')"); err != nil {
			return err
		}
		waits := db.writer.Stats().WaitCount
		go func() {
			results <- db.WithinTransaction(ctx, func(nextCtx context.Context) error {
				_, err := db.Exec(nextCtx, "INSERT INTO entries VALUES ('transaction')")
				return err
			})
		}()
		go func() {
			_, err := db.Exec(ctx, "INSERT INTO entries VALUES ('exec')")
			results <- err
		}()
		require.Eventually(t, func() bool {
			return db.writer.Stats().WaitCount >= waits+2
		}, time.Second, time.Millisecond, "both writers must wait for the pool connection")
		select {
		case err := <-results:
			t.Fatalf("a queued write completed before the active transaction: %v", err)
		default:
		}

		// Reads without the transaction context must remain available and see only committed data.
		var count int
		require.NoError(t, db.Get(ctx, &count, "SELECT count(*) FROM entries"))
		assert.Equal(t, 1, count)
		var ids []string
		require.NoError(t, db.Select(ctx, &ids, "SELECT id FROM entries"))
		assert.Equal(t, []string{"committed"}, ids)
		return nil
	}))
	for range 2 {
		require.NoError(t, <-results)
	}
	var ids []string
	require.NoError(t, db.Select(ctx, &ids, "SELECT id FROM entries ORDER BY id"))
	assert.Equal(t, []string{"committed", "exec", "pending", "transaction"}, ids)
}

func TestSQLiteQueuedWritesHonorCancellation(t *testing.T) {
	for _, transactional := range []bool{false, true} {
		name := "exec"
		if transactional {
			name = "transaction"
		}
		t.Run(name, func(t *testing.T) {
			db, err := OpenSQLite(t.Context(), t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			_, err = db.Exec(ctx, "CREATE TABLE entries (id TEXT PRIMARY KEY)")
			require.NoError(t, err)
			write := func(ctx context.Context) error {
				_, err := db.Exec(ctx, "INSERT INTO entries VALUES ('queued')")
				return err
			}
			require.NoError(t, db.WithinTransaction(ctx, func(context.Context) error {
				queuedCtx, cancelQueued := context.WithCancel(ctx)
				defer cancelQueued()
				waits := db.writer.Stats().WaitCount
				result := make(chan error, 1)
				go func() {
					if transactional {
						result <- db.WithinTransaction(queuedCtx, write)
					} else {
						result <- write(queuedCtx)
					}
				}()
				require.Eventually(t, func() bool {
					return db.writer.Stats().WaitCount > waits
				}, time.Second, time.Millisecond)
				cancelQueued()
				require.ErrorIs(t, <-result, context.Canceled)
				return nil
			}))
			var count int
			require.NoError(t, db.Get(ctx, &count, "SELECT count(*) FROM entries"))
			assert.Zero(t, count, "canceled writes must not run later")
			require.NoError(t, write(ctx), "canceling a waiter must not block subsequent writes")
		})
	}
}

func TestSQLiteReadersAreReadOnly(t *testing.T) {
	db, err := OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.Exec(t.Context(), "CREATE TABLE entries (id TEXT PRIMARY KEY)")
	require.NoError(t, err)
	var id string
	require.Error(t, db.Get(t.Context(), &id, "INSERT INTO entries VALUES ('get') RETURNING id"))
	var ids []string
	require.Error(t, db.Select(t.Context(), &ids, "INSERT INTO entries VALUES ('select') RETURNING id"))
	require.NoError(t, db.Select(t.Context(), &ids, "SELECT id FROM entries"))
	assert.Empty(t, ids)
}

func TestSQLiteCloseReleasesBothPools(t *testing.T) {
	db, err := OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	require.NoError(t, db.Close())
	assert.Error(t, db.writer.PingContext(t.Context()))
	assert.Error(t, db.reader.PingContext(t.Context()))
}
