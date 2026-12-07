package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jamaalul/proyek1pbl/internal/testguard"
)

// Run only against the explicitly provisioned disposable P3A database.
func TestTxManager_Postgres(t *testing.T) {
	dsn := os.Getenv("P3A_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("P3A_TEST_DATABASE_URL not set; disposable PostgreSQL required")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid P3A test database configuration")
	}
	if cfg.ConnConfig.Database != "p3a_tx_verify" || cfg.ConnConfig.Host != "127.0.0.1" {
		t.Fatal("P3A tests require the dedicated loopback database p3a_tx_verify")
	}
	cfg.MaxConns = 1
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal("cannot create P3A test pool")
	}
	t.Cleanup(pool.Close)
	if err := testguard.Postgres(ctx, pool); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `
		CREATE TABLE tx_probe (id int UNIQUE DEFERRABLE INITIALLY DEFERRED, code text NOT NULL DEFAULT '');
		CREATE FUNCTION tx_probe_abort() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.code <> '' THEN RAISE EXCEPTION 'P3A injected transaction abort' USING ERRCODE = NEW.code; END IF;
			RETURN NEW;
		END $$;
		CREATE CONSTRAINT TRIGGER tx_probe_abort AFTER INSERT ON tx_probe
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION tx_probe_abort();`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if err := testguard.Postgres(cleanupCtx, pool); err != nil {
			t.Error(err)
			return
		}
		if _, err := pool.Exec(cleanupCtx, "DROP TABLE tx_probe; DROP FUNCTION tx_probe_abort()"); err != nil {
			t.Errorf("test object cleanup: %v", err)
		}
	})
	m := NewTxManager(pool)
	checkRows := func(t *testing.T, want int) {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM tx_probe").Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != want || pool.Stat().AcquiredConns() != 0 {
			t.Fatalf("rows=%d acquired=%d, want rows=%d and no held connection", count, pool.Stat().AcquiredConns(), want)
		}
		if _, err := pool.Exec(ctx, "TRUNCATE tx_probe"); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("commit", func(t *testing.T) {
		err := m.WithTx(ctx, func(tx DBTX) error {
			_, err := tx.Exec(ctx, "INSERT INTO tx_probe(id) VALUES (1)")
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		checkRows(t, 1)
	})
	t.Run("callback failure rolls back", func(t *testing.T) {
		want := errors.New("callback failed")
		err := m.WithTx(ctx, func(tx DBTX) error {
			if _, err := tx.Exec(ctx, "INSERT INTO tx_probe(id) VALUES (1)"); err != nil {
				return err
			}
			return want
		})
		if !errors.Is(err, want) {
			t.Fatalf("expected callback error, got %v", err)
		}
		checkRows(t, 0)
	})
	t.Run("cancelled rollback releases connection", func(t *testing.T) {
		callCtx, callCancel := context.WithCancel(ctx)
		defer callCancel()
		var conn *pgx.Conn
		err := m.WithTx(callCtx, func(tx DBTX) error {
			conn = tx.(pgx.Tx).Conn()
			if _, err := tx.Exec(callCtx, "INSERT INTO tx_probe(id) VALUES (1)"); err != nil {
				return err
			}
			callCancel()
			return callCtx.Err()
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
		t.Logf("rollback with cancelled context: connection closed=%t", conn.IsClosed())
		checkRows(t, 0)
	})
	t.Run("panic rolls back", func(t *testing.T) {
		func() {
			defer func() {
				if got := recover(); got != "P3A panic" {
					t.Errorf("unexpected panic: %v", got)
				}
			}()
			_ = m.WithTx(ctx, func(tx DBTX) error {
				if _, err := tx.Exec(ctx, "INSERT INTO tx_probe(id) VALUES (1)"); err != nil {
					t.Fatal(err)
				}
				panic("P3A panic")
			})
		}()
		checkRows(t, 0)
	})
	for _, phase := range []string{"callback", "commit"} {
		for _, code := range []string{"40001", "40P01"} {
			t.Run(phase+" abort "+code, func(t *testing.T) {
				attempts := 0
				err := m.WithTx(ctx, func(tx DBTX) error {
					attempts++
					if phase == "callback" {
						if _, err := tx.Exec(ctx, "INSERT INTO tx_probe(id) VALUES (1)"); err != nil {
							return err
						}
						if attempts == 1 {
							_, err := tx.Exec(ctx, fmt.Sprintf("DO $$ BEGIN RAISE EXCEPTION 'P3A abort' USING ERRCODE = '%s'; END $$", code))
							return err
						}
						return nil
					}
					abortCode := ""
					if attempts == 1 {
						abortCode = code
					}
					_, err := tx.Exec(ctx, "INSERT INTO tx_probe(id, code) VALUES (1, $1)", abortCode)
					return err
				})
				if err != nil || attempts != 2 {
					t.Fatalf("err=%v attempts=%d, want successful retry", err, attempts)
				}
				checkRows(t, 1)
			})
		}
	}
	t.Run("deferred unique commit failure does not retry", func(t *testing.T) {
		attempts := 0
		err := m.WithTx(ctx, func(tx DBTX) error {
			attempts++
			_, err := tx.Exec(ctx, "INSERT INTO tx_probe(id) VALUES (1), (1)")
			return err
		})
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23505" || attempts != 1 {
			t.Fatalf("err=%v attempts=%d, want 23505 without retry", err, attempts)
		}
		checkRows(t, 0)
	})
	t.Run("aborted transaction cannot commit", func(t *testing.T) {
		attempts := 0
		err := m.WithTx(ctx, func(tx DBTX) error {
			attempts++
			_, queryErr := tx.Exec(ctx, "SELECT 1/0")
			if queryErr == nil {
				t.Fatal("expected query failure")
			}
			return nil // Simulate a caller incorrectly ignoring the query error.
		})
		if !errors.Is(err, pgx.ErrTxCommitRollback) || attempts != 1 {
			t.Fatalf("err=%v attempts=%d, want ErrTxCommitRollback without retry", err, attempts)
		}
		checkRows(t, 0)
	})
	t.Run("cancelled before begin", func(t *testing.T) {
		callCtx, callCancel := context.WithCancel(ctx)
		callCancel()
		called := false
		err := m.WithTx(callCtx, func(DBTX) error { called = true; return nil })
		if !errors.Is(err, context.Canceled) || called {
			t.Fatalf("err=%v called=%t, want cancellation without callback", err, called)
		}
		checkRows(t, 0)
	})
	t.Run("cancelled before commit", func(t *testing.T) {
		callCtx, callCancel := context.WithCancel(ctx)
		defer callCancel()
		attempts := 0
		err := m.WithTx(callCtx, func(tx DBTX) error {
			attempts++
			if _, err := tx.Exec(callCtx, "INSERT INTO tx_probe(id) VALUES (1)"); err != nil {
				return err
			}
			callCancel()
			return nil
		})
		if !errors.Is(err, context.Canceled) || attempts != 1 {
			t.Fatalf("err=%v attempts=%d, want cancellation without retry", err, attempts)
		}
		checkRows(t, 0)
	})
	t.Run("closed connection at commit does not retry", func(t *testing.T) {
		attempts := 0
		err := m.WithTx(ctx, func(tx DBTX) error {
			attempts++
			if _, err := tx.Exec(ctx, "INSERT INTO tx_probe(id) VALUES (1)"); err != nil {
				return err
			}
			return tx.(pgx.Tx).Conn().Close(ctx)
		})
		if err == nil || attempts != 1 {
			t.Fatalf("err=%v attempts=%d, want commit failure without retry", err, attempts)
		}
		checkRows(t, 0)
	})
	t.Run("WithTxOnce does not retry server abort", func(t *testing.T) {
		attempts := 0
		err := m.WithTxOnce(ctx, func(tx DBTX) error {
			attempts++
			_, err := tx.Exec(ctx, "INSERT INTO tx_probe(id, code) VALUES (1, '40001')")
			return err
		})
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "40001" || attempts != 1 {
			t.Fatalf("err=%v attempts=%d, want 40001 without retry", err, attempts)
		}
		checkRows(t, 0)
	})
}
