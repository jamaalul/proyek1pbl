package route_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jamaalul/proyek1pbl/app/service"
	"github.com/jamaalul/proyek1pbl/config"
	"github.com/jamaalul/proyek1pbl/helper"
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
