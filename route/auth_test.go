package route_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jamaalul/proyek1pbl/app/service"
	"github.com/jamaalul/proyek1pbl/config"
	"github.com/jamaalul/proyek1pbl/helper"
	"github.com/jamaalul/proyek1pbl/middleware"
	"github.com/jamaalul/proyek1pbl/route"
)

func TestAuthRoutes_ProtectedEndpoints(t *testing.T) {
	app := config.NewApp()
	jwtMgr := helper.NewJWTManager("testsecretkey_min32characters_12345", "test-issuer", time.Hour)
	authSvc := service.NewAuthService(nil, jwtMgr, nil)

	v1 := app.Group("/api/v1")
	route.RegisterAuthRoutes(v1, authSvc, jwtMgr)

	t.Run("GetMeUnauthorizedWithoutToken", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusUnauthorized)
		}
	})

	t.Run("LogoutUnauthorizedWithoutToken", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusUnauthorized)
		}
	})
}

func TestLoginRateLimiter_SkipsSuccessfulRequests(t *testing.T) {
	app := config.NewApp()
	app.Post("/login", middleware.LoginRateLimiter(), func(c *fiber.Ctx) error {
		return c.SendStatus(http.StatusOK)
	})

	for i := 0; i < 15; i++ {
		req := httptest.NewRequest(http.MethodPost, "/login", nil)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request %d failed: %v", i, err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d status = %d, want 200 (successful requests must not trigger rate limit)", i, resp.StatusCode)
		}
	}
}
