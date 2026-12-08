package middleware

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"
	"github.com/jamaalul/proyek1pbl/helper"
)

func RequireAuth(jwtManager *helper.JWTManager, denylist ...*helper.TokenDenylist) fiber.Handler {
	var dl *helper.TokenDenylist
	if len(denylist) > 0 {
		dl = denylist[0]
	}

	return func(c *fiber.Ctx) error {
		authHeader := c.Get("Authorization")
		if authHeader == "" {
			return helper.ErrUnauthorized("UNAUTHORIZED", "header Authorization diperlukan")
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			return helper.ErrUnauthorized("UNAUTHORIZED", "format authorization harus 'Bearer <token>'")
		}

		tokenString := strings.TrimSpace(parts[1])
		authUser, err := jwtManager.Parse(tokenString)
		if err != nil {
			return helper.ErrUnauthorized("UNAUTHORIZED", err.Error())
		}

		if dl != nil && authUser.JTI != "" {
			denied, err := dl.IsDenied(c.UserContext(), authUser.JTI)
			if err != nil {
				return helper.ErrInternal(err)
			}
			if denied {
				return helper.ErrUnauthorized("UNAUTHORIZED", "token telah di-logout/dicabut")
			}
		}

		c.Locals(helper.LocalsAuthUser, authUser)
		c.Locals("jti", authUser.JTI)
		return c.Next()
	}
}

func LoginRateLimiter() fiber.Handler {
	return limiter.New(limiter.Config{
		Max:        10,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c *fiber.Ctx) string {
			return c.IP()
		},
		LimitReached: func(c *fiber.Ctx) error {
			return helper.TooManyRequests("terlalu banyak percobaan login, coba lagi setelah 1 menit")
		},
		SkipSuccessfulRequests: true,
	})
}
