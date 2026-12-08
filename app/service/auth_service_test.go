package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jamaalul/proyek1pbl/app/model"
	"github.com/jamaalul/proyek1pbl/app/repository"
	"github.com/jamaalul/proyek1pbl/app/service"
	"github.com/jamaalul/proyek1pbl/config"
	"github.com/jamaalul/proyek1pbl/helper"
	"github.com/jamaalul/proyek1pbl/route"
)

type fakeUserRepo struct {
	byID    map[int64]*model.User
	byEmail map[string]*model.User
	nextID  int64
}

func newFakeUserRepo() *fakeUserRepo {
	return &fakeUserRepo{
		byID:    make(map[int64]*model.User),
		byEmail: make(map[string]*model.User),
		nextID:  1,
	}
}

func (f *fakeUserRepo) Create(_ context.Context, _ repository.DBTX, user *model.User) error {
	key := strings.ToLower(user.Email)
	if _, exists := f.byEmail[key]; exists {
		return &pgconn.PgError{Code: "23505"}
	}
	user.ID = f.nextID
	f.nextID++
	now := time.Now()
	user.CreatedAt = now
	user.UpdatedAt = now
	cp := *user
	f.byID[user.ID] = &cp
	f.byEmail[key] = &cp
	return nil
}

func (f *fakeUserRepo) GetByID(_ context.Context, _ repository.DBTX, id int64) (*model.User, error) {
	u, ok := f.byID[id]
	if !ok {
		return nil, pgx.ErrNoRows
	}
	cp := *u
	return &cp, nil
}

func (f *fakeUserRepo) GetByEmail(_ context.Context, _ repository.DBTX, email string) (*model.User, error) {
	u, ok := f.byEmail[strings.ToLower(email)]
	if !ok {
		return nil, pgx.ErrNoRows
	}
	cp := *u
	return &cp, nil
}

func (f *fakeUserRepo) Update(_ context.Context, _ repository.DBTX, user *model.User) error {
	u, ok := f.byID[user.ID]
	if !ok {
		return pgx.ErrNoRows
	}
	u.FullName = user.FullName
	u.UpdatedAt = time.Now()
	return nil
}

func (f *fakeUserRepo) UpdatePassword(_ context.Context, _ repository.DBTX, id int64, newHash string) error {
	u, ok := f.byID[id]
	if !ok {
		return pgx.ErrNoRows
	}
	u.PasswordHash = newHash
	u.UpdatedAt = time.Now()
	return nil
}

func (f *fakeUserRepo) CountAdmins(_ context.Context, _ repository.DBTX) (int, error) {
	count := 0
	for _, u := range f.byID {
		if u.Role == model.RoleAdmin {
			count++
		}
	}
	return count, nil
}

func TestAuthService_Flow(t *testing.T) {
	app := config.NewApp()
	repo := newFakeUserRepo()
	jwtMgr := helper.NewJWTManager("testsecretkey_min32characters_12345", "test-issuer", time.Hour)
	svc := service.NewAuthService(repo, jwtMgr, nil)

	v1 := app.Group("/api/v1")
	route.RegisterAuthRoutes(v1, svc, jwtMgr)

	// 1. Register
	regReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", bytes.NewReader([]byte(`{"full_name":"Budi Santoso","email":"budi@test.com","password":"password123"}`)))
	regReq.Header.Set("Content-Type", "application/json")
	regResp, err := app.Test(regReq)
	if err != nil {
		t.Fatalf("register request failed: %v", err)
	}
	if regResp.StatusCode != http.StatusCreated {
		t.Fatalf("register status = %d, want %d", regResp.StatusCode, http.StatusCreated)
	}

	// 2. Duplicate Email -> 409
	dupReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", bytes.NewReader([]byte(`{"full_name":"Budi Dua","email":"BUDI@test.com","password":"password123"}`)))
	dupReq.Header.Set("Content-Type", "application/json")
	dupResp, err := app.Test(dupReq)
	if err != nil {
		t.Fatalf("duplicate register request failed: %v", err)
	}
	if dupResp.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate register status = %d, want %d", dupResp.StatusCode, http.StatusConflict)
	}

	// 3. Login wrong password -> 401
	badLoginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader([]byte(`{"email":"budi@test.com","password":"wrongpass"}`)))
	badLoginReq.Header.Set("Content-Type", "application/json")
	badLoginResp, err := app.Test(badLoginReq)
	if err != nil {
		t.Fatalf("bad login request failed: %v", err)
	}
	if badLoginResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad login status = %d, want %d", badLoginResp.StatusCode, http.StatusUnauthorized)
	}

	// 4. Login valid -> 200 + token
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader([]byte(`{"email":"budi@test.com","password":"password123"}`)))
	loginReq.Header.Set("Content-Type", "application/json")
	loginResp, err := app.Test(loginReq)
	if err != nil {
		t.Fatalf("login request failed: %v", err)
	}
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d, want %d", loginResp.StatusCode, http.StatusOK)
	}

	var loginBody struct {
		Success bool                    `json:"success"`
		Data    model.LoginResponseData `json:"data"`
	}
	if err := json.NewDecoder(loginResp.Body).Decode(&loginBody); err != nil {
		t.Fatalf("decode login response failed: %v", err)
	}
	if loginBody.Data.Token == "" || loginBody.Data.User.Role != model.RolePasien {
		t.Fatalf("unexpected login response data: %+v", loginBody.Data)
	}

	// 5. GET /me
	meReq := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+loginBody.Data.Token)
	meResp, err := app.Test(meReq)
	if err != nil {
		t.Fatalf("get me failed: %v", err)
	}
	if meResp.StatusCode != http.StatusOK {
		t.Fatalf("get me status = %d, want %d", meResp.StatusCode, http.StatusOK)
	}

	// 6. PUT /me
	updReq := httptest.NewRequest(http.MethodPut, "/api/v1/me", bytes.NewReader([]byte(`{"full_name":"Budi Updated"}`)))
	updReq.Header.Set("Content-Type", "application/json")
	updReq.Header.Set("Authorization", "Bearer "+loginBody.Data.Token)
	updResp, err := app.Test(updReq)
	if err != nil {
		t.Fatalf("update me failed: %v", err)
	}
	if updResp.StatusCode != http.StatusOK {
		t.Fatalf("update me status = %d, want %d", updResp.StatusCode, http.StatusOK)
	}

	// 7. PUT /me/password wrong current password -> 422
	badPwReq := httptest.NewRequest(http.MethodPut, "/api/v1/me/password", bytes.NewReader([]byte(`{"current_password":"wrong","new_password":"newpassword123"}`)))
	badPwReq.Header.Set("Content-Type", "application/json")
	badPwReq.Header.Set("Authorization", "Bearer "+loginBody.Data.Token)
	badPwResp, err := app.Test(badPwReq)
	if err != nil {
		t.Fatalf("bad password change failed: %v", err)
	}
	if badPwResp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("bad password change status = %d, want %d", badPwResp.StatusCode, http.StatusUnprocessableEntity)
	}

	// 8. PUT /me/password valid -> 200
	pwReq := httptest.NewRequest(http.MethodPut, "/api/v1/me/password", bytes.NewReader([]byte(`{"current_password":"password123","new_password":"newpassword123"}`)))
	pwReq.Header.Set("Content-Type", "application/json")
	pwReq.Header.Set("Authorization", "Bearer "+loginBody.Data.Token)
	pwResp, err := app.Test(pwReq)
	if err != nil {
		t.Fatalf("password change failed: %v", err)
	}
	if pwResp.StatusCode != http.StatusOK {
		t.Fatalf("password change status = %d, want %d", pwResp.StatusCode, http.StatusOK)
	}
}
