package database

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jamaalul/proyek1pbl/internal/testguard"
)

func poolTestEnv(t *testing.T) {
	t.Helper()
	for key, value := range map[string]string{"DB_HOST": "127.0.0.1", "DB_PORT": "1", "DB_USER": "postgres", "DB_PASSWORD": "test-only", "DB_NAME": "p5a_pool_verify", "DB_SSLMODE": "disable", "DB_MAX_CONNS": ""} {
		t.Setenv(key, value)
	}
}

func TestNewPool_InvalidConfig(t *testing.T) {
	for _, tc := range []struct{ key, value string }{{"DB_PORT", "invalid"}, {"DB_SSLMODE", "invalid"}, {"DB_MAX_CONNS", "abc"}, {"DB_MAX_CONNS", "1"}, {"DB_MAX_CONNS", "2147483648"}} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			poolTestEnv(t)
			t.Setenv(tc.key, tc.value)
			pool, err := NewPool(context.Background())
			if pool != nil {
				pool.Close()
				t.Fatal("unexpected pool")
			}
			if err == nil || strings.Contains(err.Error(), "test-only") {
				t.Fatal("expected sanitized configuration error")
			}
		})
	}
}

func TestNewPool_StalledHandshakeIsBounded(t *testing.T) {
	poolTestEnv(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	t.Setenv("DB_PORT", port)
	var wg sync.WaitGroup
	release := make(chan struct{})
	accepted := make(chan struct{}, 10)
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func() { defer wg.Done(); defer conn.Close(); accepted <- struct{}{}; <-release }()
		}
	}()
	defer func() { listener.Close(); close(release); wg.Wait() }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		pool, err := NewPool(ctx)
		if pool != nil {
			pool.Close()
		}
		done <- err
	}()
	select {
	case <-accepted:
	case <-time.After(3 * time.Second):
		t.Fatal("no handshake connection")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	case <-time.After(7 * time.Second):
		t.Error("NewPool cleanup exceeded 7s after cancellation; background handshake is not bounded to 5s")
	}
}

func TestNewPool_Postgres(t *testing.T) {
	dsn := os.Getenv("P5A_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("P5A_TEST_DATABASE_URL not set; disposable PostgreSQL required")
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Hostname() != "127.0.0.1" || u.Path != "/p5a_pool_verify" || u.User == nil {
		t.Fatal("dedicated loopback database p5a_pool_verify required")
	}
	poolTestEnv(t)
	password, _ := u.User.Password()
	t.Setenv("DB_PORT", u.Port())
	t.Setenv("DB_USER", u.User.Username())
	t.Setenv("DB_PASSWORD", password)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := NewPool(ctx)
	if err != nil {
		t.Fatal("startup ping failed")
	}
	defer pool.Close()
	if err := testguard.Postgres(ctx, pool); err != nil {
		t.Fatal(err)
	}
	cfg := pool.Config()
	if cfg.MaxConns != 10 || cfg.MinConns != 2 || cfg.MaxConnLifetime != time.Hour || cfg.MaxConnIdleTime != 30*time.Minute || cfg.ConnConfig.ConnectTimeout != 5*time.Second {
		t.Errorf("unexpected pool config: max=%d min=%d lifetime=%s idle=%s connect=%s", cfg.MaxConns, cfg.MinConns, cfg.MaxConnLifetime, cfg.MaxConnIdleTime, cfg.ConnConfig.ConnectTimeout)
	}
	for i := 0; i < 20; i++ {
		var n int
		if err := pool.QueryRow(ctx, "SELECT 1").Scan(&n); err != nil || n != 1 {
			t.Fatalf("query failed: %v", err)
		}
	}
	if pool.Stat().AcquiredConns() != 0 {
		t.Fatal("connection not released")
	}
	var held []*pgxpool.Conn
	defer func() {
		for _, conn := range held {
			conn.Release()
		}
	}()
	for i := 0; i < 10; i++ {
		conn, err := pool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, conn)
	}
	if pool.Stat().AcquiredConns() != 10 || pool.Stat().TotalConns() != 10 {
		t.Fatal("pool did not enforce ten acquired connections")
	}
	blocked, unblock := context.WithTimeout(ctx, 50*time.Millisecond)
	defer unblock()
	if conn, err := pool.Acquire(blocked); !errors.Is(err, context.DeadlineExceeded) {
		if conn != nil {
			conn.Release()
		}
		t.Fatalf("saturated acquire: %v", err)
	}
	for _, conn := range held {
		conn.Release()
	}
	held = nil
	if pool.Stat().AcquiredConns() != 0 {
		t.Fatal("acquired connection leak")
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if err := pool.Ping(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ping: %v", err)
	}
	pool.Close()
	if _, err := pool.Acquire(ctx); err == nil || pool.Stat().TotalConns() != 0 {
		t.Fatal("pool did not close")
	}
	for _, tc := range []struct{ key, value string }{{"DB_NAME", "p5a_nonexistent"}, {"DB_PASSWORD", "wrong-test-password"}, {"DB_PORT", "1"}} {
		t.Run("unavailable "+tc.key, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			p, err := NewPool(ctx)
			if p != nil {
				p.Close()
				t.Fatal("unexpected pool on startup failure")
			}
			if err == nil {
				t.Fatal("startup error lost")
			}
		})
	}
	p, err := NewPool(cancelled)
	if p != nil {
		p.Close()
		t.Fatal("cancelled startup returned pool")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled startup: %v", err)
	}
}
