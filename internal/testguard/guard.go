// Package testguard checks explicit provisioning before integration tests mutate data.
// It is imported only by tests; provisioning, never a test, creates the markers.
package testguard

import (
	"context"
	"errors"
	"net"
	"os"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const RedisDB = 15

func token() (string, error) {
	v := os.Getenv("P6B_TEST_INSTANCE_TOKEN")
	if !regexp.MustCompile(`^[a-f0-9]{32,}$`).MatchString(v) {
		return "", errors.New("P6B_TEST_INSTANCE_TOKEN must be a freshly provisioned random hex token (at least 32 characters)")
	}
	return v, nil
}

func Postgres(ctx context.Context, pool *pgxpool.Pool) error {
	want, err := token()
	if err != nil {
		return err
	}
	var got string
	err = pool.QueryRow(ctx, `SELECT token FROM p6b_test_guard.ownership WHERE database_name = current_database()`).Scan(&got)
	if err != nil || got != want {
		return errors.New("PostgreSQL disposable ownership marker missing or mismatched; refusing mutation/cleanup")
	}
	return nil
}

func Redis(ctx context.Context, addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" {
		return errors.New("disposable loopback Redis required")
	}
	want, err := token()
	if err != nil {
		return err
	}
	client := redis.NewClient(&redis.Options{Addr: addr, DB: RedisDB, DialTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second})
	defer client.Close()
	got, err := client.Get(ctx, "p6b:disposable-owner").Result()
	if err != nil || got != want {
		return errors.New("Redis disposable ownership marker missing or mismatched; refusing worker startup")
	}
	return nil
}
