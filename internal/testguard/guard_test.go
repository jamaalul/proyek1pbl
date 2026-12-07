package testguard

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestInvalidTokenRefusesAccess(t *testing.T) {
	for _, value := range []string{"", "invalid", "0123456789abcdef"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("P6B_TEST_INSTANCE_TOKEN", value)
			if err := Postgres(context.Background(), nil); err == nil {
				t.Fatal("invalid token accepted")
			}
			if err := Redis(context.Background(), "127.0.0.1:1"); err == nil {
				t.Fatal("invalid token accepted")
			}
		})
	}
}

func TestOwnershipMarkers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	checks := map[string]func() error{}
	if dsn := os.Getenv("P5A_TEST_DATABASE_URL"); dsn != "" {
		cfg, err := pgxpool.ParseConfig(dsn)
		if err != nil {
			t.Fatal("invalid disposable database configuration")
		}
		cfg.ConnConfig.Database = "postgres" // Provisioner does not mark this DB.
		unmarked, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal("cannot open unmarked disposable database")
		}
		defer unmarked.Close()
		if err := Postgres(ctx, unmarked); err == nil {
			t.Fatal("accepted database without provisioning marker")
		}
		pool, err := pgxpool.New(ctx, dsn)
		if err != nil {
			t.Fatal("invalid disposable database")
		}
		defer pool.Close()
		checks["postgres"] = func() error { return Postgres(ctx, pool) }
	}
	if addr := os.Getenv("P5A_TEST_REDIS_ADDR"); addr != "" {
		checks["redis"] = func() error { return Redis(ctx, addr) }
	}
	if len(checks) == 0 {
		t.Skip("disposable services required for marker verification")
	}
	for name, check := range checks {
		t.Run(name, func(t *testing.T) {
			if err := check(); err != nil {
				t.Fatal(err)
			}
			for _, token := range []string{"", "invalid", "00000000000000000000000000000000"} {
				t.Run("reject-"+token, func(t *testing.T) {
					t.Setenv("P6B_TEST_INSTANCE_TOKEN", token)
					if err := check(); err == nil {
						t.Fatal("accepted absent, invalid or mismatched ownership token")
					}
				})
			}
		})
	}
}
