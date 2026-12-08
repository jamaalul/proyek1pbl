package route_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jamaalul/proyek1pbl/config"
	"github.com/jamaalul/proyek1pbl/route"
)

func TestHealthEndpoint_ReportsPostgresAndRedis(t *testing.T) {
	app := config.NewApp()
	route.Register(app, route.Dependencies{})

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("health request failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	var body struct {
		Success bool              `json:"success"`
		Data    map[string]string `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if _, ok := body.Data["postgres"]; !ok {
		t.Errorf("expected postgres key in /health data, got %+v", body.Data)
	}
	if _, ok := body.Data["redis"]; !ok {
		t.Errorf("expected redis key in /health data, got %+v", body.Data)
	}
}
