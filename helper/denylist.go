package helper

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

type TokenDenylist struct {
	client *redis.Client
}

func NewTokenDenylist(client *redis.Client) *TokenDenylist {
	return &TokenDenylist{client: client}
}

func (d *TokenDenylist) Deny(ctx context.Context, jti string, ttl time.Duration) error {
	if d == nil || d.client == nil || jti == "" || ttl <= 0 {
		return nil
	}
	key := fmt.Sprintf("denylist:jti:%s", jti)
	return d.client.Set(ctx, key, "revoked", ttl).Err()
}

func (d *TokenDenylist) IsDenied(ctx context.Context, jti string) (bool, error) {
	if d == nil || d.client == nil || jti == "" {
		return false, nil
	}
	key := fmt.Sprintf("denylist:jti:%s", jti)
	val, err := d.client.Get(ctx, key).Result()
	if err == redis.Nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return val == "revoked", nil
}
