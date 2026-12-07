package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var _ DBTX = (*pgxpool.Pool)(nil)
var _ DBTX = (pgx.Tx)(nil)

func TestTxManager_ErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		attempts int
	}{
		{"wrapped serialization", fmt.Errorf("commit transaction: %w", &pgconn.PgError{Code: "40001"}), 4},
		{"wrapped deadlock", fmt.Errorf("transaction callback: %w", &pgconn.PgError{Code: "40P01"}), 4},
		{"unknown commit outcome", fmt.Errorf("commit transaction: %w", errors.New("connection lost")), 1},
		{"commit rollback", pgx.ErrTxCommitRollback, 1},
		{"cancelled", context.Canceled, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewTxManager(nil)
			attempts := 0
			m.runTxOnce = func(context.Context, func(DBTX) error) error {
				attempts++
				return tc.err
			}
			start := time.Now()
			err := m.WithTx(context.Background(), func(DBTX) error { return nil })
			if !errors.Is(err, tc.err) || attempts != tc.attempts {
				t.Fatalf("err=%v attempts=%d, want original error and %d attempts", err, attempts, tc.attempts)
			}
			if tc.attempts == 4 && time.Since(start) < 350*time.Millisecond {
				t.Fatal("retry did not honor cumulative 50/100/200ms backoff")
			}
		})
	}
}

func TestTxManager_CancellationDuringBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		m := NewTxManager(nil)
		attempts := 0
		m.runTxOnce = func(context.Context, func(DBTX) error) error {
			attempts++
			return &pgconn.PgError{Code: "40001"}
		}
		done := make(chan error, 1)
		go func() { done <- m.WithTx(ctx, func(DBTX) error { return nil }) }()
		// Fake time cannot advance while this goroutine runs. Wait proves the
		// transaction goroutine has reached its backoff select before cancellation.
		synctest.Wait()
		if attempts != 1 {
			t.Fatalf("expected one attempt before cancellation, got %d", attempts)
		}
		select {
		case err := <-done:
			t.Fatalf("returned before cancellation: %v", err)
		default:
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
		if attempts != 1 {
			t.Fatalf("retried after cancellation: %d", attempts)
		}
	})
}

func TestTxManager_RetryLogic(t *testing.T) {
	t.Run("SuccessOnFirstAttempt", func(t *testing.T) {
		m := NewTxManager(nil)
		attempts := 0
		m.runTxOnce = func(ctx context.Context, fn func(tx DBTX) error) error {
			attempts++
			return nil
		}

		err := m.WithTx(context.Background(), func(tx DBTX) error {
			return nil
		})

		if err != nil {
			t.Fatalf("expected nil error, got: %v", err)
		}
		if attempts != 1 {
			t.Errorf("expected 1 attempt, got: %d", attempts)
		}
	})

	t.Run("NonRetryableErrorFailsImmediately", func(t *testing.T) {
		m := NewTxManager(nil)
		attempts := 0
		nonRetryErr := &pgconn.PgError{Code: "23505", Message: "duplicate key"}
		m.runTxOnce = func(ctx context.Context, fn func(tx DBTX) error) error {
			attempts++
			return nonRetryErr
		}

		err := m.WithTx(context.Background(), func(tx DBTX) error {
			return nil
		})

		if !errors.Is(err, nonRetryErr) {
			t.Errorf("expected nonRetryErr, got: %v", err)
		}
		if attempts != 1 {
			t.Errorf("expected exactly 1 attempt without retry, got: %d", attempts)
		}
	})

	t.Run("RetryOnSerializationFailure_SucceedsEventually", func(t *testing.T) {
		m := NewTxManager(nil)
		attempts := 0
		serializationErr := &pgconn.PgError{Code: "40001", Message: "serialization_failure"}

		m.runTxOnce = func(ctx context.Context, fn func(tx DBTX) error) error {
			attempts++
			if attempts < 3 {
				return serializationErr
			}
			return nil
		}

		err := m.WithTx(context.Background(), func(tx DBTX) error {
			return nil
		})

		if err != nil {
			t.Fatalf("expected eventual success, got: %v", err)
		}
		if attempts != 3 {
			t.Errorf("expected 3 attempts, got: %d", attempts)
		}
	})

	t.Run("RetryOnDeadlock_GivesUpAfterMaxAttempts", func(t *testing.T) {
		m := NewTxManager(nil)
		attempts := 0
		deadlockErr := &pgconn.PgError{Code: "40P01", Message: "deadlock_detected"}

		m.runTxOnce = func(ctx context.Context, fn func(tx DBTX) error) error {
			attempts++
			return deadlockErr
		}

		err := m.WithTx(context.Background(), func(tx DBTX) error {
			return nil
		})

		if !errors.Is(err, deadlockErr) {
			t.Errorf("expected deadlockErr after exhaustion, got: %v", err)
		}
		// 1 initial attempt + 3 retries = 4 attempts total
		if attempts != 4 {
			t.Errorf("expected 4 attempts total (1 initial + 3 retries), got: %d", attempts)
		}
	})

	t.Run("WithTxOnceDoesNotRetry", func(t *testing.T) {
		m := NewTxManager(nil)
		attempts := 0
		deadlockErr := &pgconn.PgError{Code: "40P01", Message: "deadlock_detected"}

		m.runTxOnce = func(ctx context.Context, fn func(tx DBTX) error) error {
			attempts++
			return deadlockErr
		}

		err := m.WithTxOnce(context.Background(), func(tx DBTX) error {
			return nil
		})

		if !errors.Is(err, deadlockErr) {
			t.Errorf("expected deadlockErr, got: %v", err)
		}
		if attempts != 1 {
			t.Errorf("WithTxOnce should only execute 1 attempt, got: %d", attempts)
		}
	})

	t.Run("ContextCancellationAbortsRetry", func(t *testing.T) {
		m := NewTxManager(nil)
		ctx, cancel := context.WithCancel(context.Background())
		attempts := 0
		serializationErr := &pgconn.PgError{Code: "40001"}

		m.runTxOnce = func(ctx context.Context, fn func(tx DBTX) error) error {
			attempts++
			cancel() // cancel context on first failure
			return serializationErr
		}

		err := m.WithTx(ctx, func(tx DBTX) error {
			return nil
		})

		if !errors.Is(err, context.Canceled) {
			t.Errorf("expected context.Canceled error, got: %v", err)
		}
		if attempts != 1 {
			t.Errorf("expected 1 attempt before cancellation, got: %d", attempts)
		}
	})

	t.Run("NilPoolReturnsError", func(t *testing.T) {
		m := NewTxManager(nil)
		// test default runTransactionOnce with nil pool
		err := m.runTransactionOnce(context.Background(), func(tx DBTX) error {
			return nil
		})
		if err == nil || err.Error() != "database pool is not initialized" {
			t.Errorf("expected 'database pool is not initialized', got: %v", err)
		}
	})
}
