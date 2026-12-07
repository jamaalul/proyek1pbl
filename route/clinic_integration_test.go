package route_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jamaalul/proyek1pbl/app/model"
	"github.com/jamaalul/proyek1pbl/app/repository"
	"github.com/jamaalul/proyek1pbl/app/service"
	"github.com/jamaalul/proyek1pbl/config"
	"github.com/jamaalul/proyek1pbl/helper"
	"github.com/jamaalul/proyek1pbl/internal/testguard"
	"github.com/jamaalul/proyek1pbl/route"
)

func TestClinicMaster_Postgres(t *testing.T) {
	dsn := os.Getenv("P4_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("P4_TEST_DATABASE_URL not set; disposable PostgreSQL required")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid P4 database configuration")
	}
	if cfg.ConnConfig.Host != "127.0.0.1" || cfg.ConnConfig.Database != "p4_clinic_verify" {
		t.Fatal("P4 requires the dedicated loopback database p4_clinic_verify")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal("cannot create P4 database pool")
	}
	t.Cleanup(pool.Close)
	if err := testguard.Postgres(ctx, pool); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	files, err := filepath.Glob("../migrations/*.up.sql")
	if err != nil || len(files) != 8 {
		t.Fatal("expected eight migration files")
	}
	for _, file := range files {
		sql, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(sql))
	}
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := testguard.Postgres(cleanupCtx, pool); err != nil {
			t.Error(err)
			return
		}
		for i := len(files) - 1; i >= 0; i-- {
			sql, err := os.ReadFile(strings.Replace(files[i], ".up.sql", ".down.sql", 1))
			if err != nil {
				t.Error(err)
				return
			}
			if _, err := pool.Exec(cleanupCtx, string(sql)); err != nil {
				t.Error(err)
				return
			}
		}
	})
	app := config.NewApp()
	jwt := helper.NewJWTManager("p4-local-test-key-not-production", "p4-test", time.Hour)
	perms := helper.NewPermissionSet(helper.DefaultClinicPermissions())
	route.RegisterClinicRoutes(app.Group("/api/v1"), service.NewClinicService(repository.NewClinicRepository(pool), repository.NewTxManager(pool)), jwt, perms)
	tokens := map[string]string{}
	for _, role := range []string{"admin", "pasien", "dokter"} {
		token, err := jwt.GenerateTokenFor(999, "p4@example.test", role)
		if err != nil {
			t.Fatal("cannot generate local test token")
		}
		tokens[role] = token
	}
	request := func(t *testing.T, method, path, role string, body any, status int, code string) json.RawMessage {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(string(data)))
		req.Header.Set("Content-Type", "application/json")
		if role != "" {
			req.Header.Set("Authorization", "Bearer "+tokens[role])
		}
		resp, err := app.Test(req, 10000)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		var envelope struct {
			Success bool              `json:"success"`
			Message string            `json:"message"`
			Data    json.RawMessage   `json:"data"`
			Errors  []model.ErrorItem `json:"errors"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		if resp.StatusCode != status || envelope.Success != (status < 400) || envelope.Message == "" {
			t.Fatalf("%s %s: HTTP=%d success=%t, want HTTP=%d", method, path, resp.StatusCode, envelope.Success, status)
		}
		if code != "" && (len(envelope.Errors) == 0 || envelope.Errors[0].Code != code) {
			t.Fatalf("%s %s: errors=%+v, want %s", method, path, envelope.Errors, code)
		}
		if status == http.StatusCreated && !strings.HasPrefix(resp.Header.Get("Location"), "/api/v1"+path+"/") {
			t.Fatal("created response missing Location")
		}
		return envelope.Data
	}
	decode := func(raw json.RawMessage, dest any) {
		t.Helper()
		if err := json.Unmarshal(raw, dest); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("all seven routes enforce auth and manage permission", func(t *testing.T) {
		for _, endpoint := range []struct{ method, path string }{
			{"GET", "/polyclinics"}, {"POST", "/polyclinics"}, {"GET", "/doctors"},
			{"POST", "/doctors"}, {"GET", "/schedules"}, {"POST", "/schedules"}, {"PUT", "/schedules/1"},
		} {
			t.Run(endpoint.method+endpoint.path, func(t *testing.T) {
				request(t, endpoint.method, endpoint.path, "", nil, 401, "UNAUTHORIZED")
				for _, role := range []string{"pasien", "dokter"} {
					status, code := 403, "FORBIDDEN"
					if endpoint.method == "GET" {
						status, code = 200, ""
					}
					request(t, endpoint.method, endpoint.path, role, nil, status, code)
				}
			})
		}
	})
	var poly model.Polyclinic
	decode(request(t, "POST", "/polyclinics", "admin", map[string]string{"name": "P4 General", "description": "P4 clinic"}, 201, ""), &poly)
	if poly.ID == 0 || poly.Description != "P4 clinic" {
		t.Fatal("invalid created polyclinic")
	}
	t.Run("polyclinic validation duplicate and list", func(t *testing.T) {
		for _, name := range []string{"", "A", strings.Repeat("a", 101)} {
			request(t, "POST", "/polyclinics", "admin", map[string]string{"name": name}, 422, "VALIDATION_ERROR")
		}
		request(t, "POST", "/polyclinics", "admin", map[string]string{"name": poly.Name}, 409, "CONFLICT")
		var list []model.Polyclinic
		decode(request(t, "GET", "/polyclinics", "admin", nil, 200, ""), &list)
		if len(list) != 1 || list[0].ID != poly.ID {
			t.Fatalf("unexpected polyclinic list: %+v", list)
		}
	})
	password := "P4-local-test-password"
	doctorBody := model.CreateDoctorRequest{FullName: "P4 Doctor", Email: "doctor@example.test", Password: password, PolyclinicID: poly.ID, Specialization: "General"}
	var doctor model.Doctor
	decode(request(t, "POST", "/doctors", "admin", doctorBody, 201, ""), &doctor)
	t.Run("doctor atomic creation password duplicate and list", func(t *testing.T) {
		var role, hash string
		if err := pool.QueryRow(ctx, "SELECT role,password_hash FROM users WHERE id=$1", doctor.UserID).Scan(&role, &hash); err != nil {
			t.Fatal(err)
		}
		if role != "dokter" || hash == password || !helper.VerifyPassword(hash, password) || doctor.ID == 0 || doctor.PolyclinicID != poly.ID {
			t.Fatal("doctor user/profile/hash mismatch")
		}
		duplicate := doctorBody
		duplicate.Email = "DOCTOR@example.test"
		request(t, "POST", "/doctors", "admin", duplicate, 409, "EMAIL_TAKEN")
		broken := doctorBody
		broken.Email, broken.PolyclinicID = "orphan@example.test", 999999
		request(t, "POST", "/doctors", "admin", broken, 404, "NOT_FOUND")
		var orphans int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE email=$1", broken.Email).Scan(&orphans); err != nil || orphans != 0 {
			t.Fatalf("orphan count=%d err=%v", orphans, err)
		}
		for _, filter := range []string{"", fmt.Sprintf("?polyclinic_id=%d", poly.ID), "?polyclinic_id=999999"} {
			var list []model.Doctor
			decode(request(t, "GET", "/doctors"+filter, "admin", nil, 200, ""), &list)
			want := 1
			if strings.Contains(filter, "999999") {
				want = 0
			}
			if len(list) != want {
				t.Fatalf("doctor filter=%s len=%d want=%d", filter, len(list), want)
			}
		}
	})
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(loc).Format("2006-01-02")
	future := time.Now().In(loc).AddDate(0, 0, 7).Format("2006-01-02")
	body := model.CreateScheduleRequest{DoctorID: doctor.ID, PracticeDate: future, StartTime: "09:00", EndTime: "10:00", Quota: 3}
	var schedule model.DoctorSchedule
	decode(request(t, "POST", "/schedules", "admin", body, 201, ""), &schedule)
	schedulePath := fmt.Sprintf("/schedules/%d", schedule.ID)
	t.Run("create counters", func(t *testing.T) {
		if schedule.BookedCount != 0 || schedule.RemainingQuota != schedule.Quota {
			t.Fatalf("create quota=%d booked=%d remaining=%d", schedule.Quota, schedule.BookedCount, schedule.RemainingQuota)
		}
	})
	t.Run("invalid schedule input", func(t *testing.T) {
		for _, tc := range []struct{ name, date, start, end string }{
			{"invalid calendar", "2099-02-30", "09:00", "10:00"},
			{"invalid month", "2099-13-01", "09:00", "10:00"},
			{"wrong date format", "2099/01/02", "09:00", "10:00"},
			{"past Jakarta day", time.Now().In(loc).AddDate(0, 0, -1).Format("2006-01-02"), "09:00", "10:00"},
			{"invalid hour", future, "25:00", "26:00"},
			{"invalid minute", future, "09:70", "10:00"},
			{"equal times", future, "09:00", "09:00"},
			{"reversed times", future, "10:00", "09:00"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				bad := body
				bad.PracticeDate, bad.StartTime, bad.EndTime = tc.date, tc.start, tc.end
				request(t, "POST", "/schedules", "admin", bad, 422, "VALIDATION_ERROR")
			})
		}
		for _, patch := range []map[string]string{{"start_time": "09:70"}, {"end_time": "25:00"}, {"end_time": "09:00"}, {"start_time": "11:00"}} {
			request(t, "PUT", schedulePath, "admin", patch, 422, "VALIDATION_ERROR")
		}
	})
	t.Run("today overlap adjacency and partial update", func(t *testing.T) {
		todayBody := body
		todayBody.PracticeDate = today
		request(t, "POST", "/schedules", "admin", todayBody, 201, "")
		overlap := body
		overlap.StartTime, overlap.EndTime = "09:30", "10:30"
		request(t, "POST", "/schedules", "admin", overlap, 409, "SCHEDULE_OVERLAP")
		adjacent := body
		adjacent.StartTime, adjacent.EndTime = "10:00", "11:00"
		request(t, "POST", "/schedules", "admin", adjacent, 201, "")
		request(t, "PUT", schedulePath, "admin", map[string]string{"end_time": "10:30"}, 409, "SCHEDULE_OVERLAP")
		var updated model.DoctorSchedule
		decode(request(t, "PUT", schedulePath, "admin", map[string]string{"start_time": "09:15"}, 200, ""), &updated)
		if updated.StartTime != "09:15" || updated.EndTime != "10:00" {
			t.Fatal("partial schedule update lost existing fields")
		}
	})
	t.Run("list filters and counters", func(t *testing.T) {
		exec(`INSERT INTO users(full_name,email,password_hash,role) VALUES ('P4 Patient','patient@example.test','x','pasien')`)
		exec(`INSERT INTO appointments(patient_id,schedule_id,queue_number,status)
			SELECT id,$1,1,'completed' FROM users WHERE email='patient@example.test'`, schedule.ID)
		exec(`INSERT INTO appointments(patient_id,schedule_id,queue_number,status)
			SELECT id,$1,2,'cancelled' FROM users WHERE email='patient@example.test'`, schedule.ID)
		for _, tc := range []struct {
			query string
			want  int
		}{
			{"", 3}, {fmt.Sprintf("doctor_id=%d", doctor.ID), 3}, {fmt.Sprintf("polyclinic_id=%d", poly.ID), 3},
			{"date=" + future, 2}, {"from=" + future + "&to=" + future, 2},
			{"doctor_id=999999", 0}, {"polyclinic_id=999999", 0}, {"date=2099-12-31", 0},
			{"from=2099-12-31", 0}, {"to=2000-01-01", 0},
		} {
			var list []model.DoctorSchedule
			decode(request(t, "GET", "/schedules?"+tc.query, "admin", nil, 200, ""), &list)
			if len(list) != tc.want {
				t.Fatalf("query=%s len=%d want=%d", tc.query, len(list), tc.want)
			}
			for _, item := range list {
				if item.ID == schedule.ID && (item.BookedCount != 1 || item.RemainingQuota != 2) {
					t.Fatalf("inconsistent counters: %+v", item)
				}
			}
		}
	})
	t.Run("invalid query parameters", func(t *testing.T) {
		for _, path := range []string{"/doctors?polyclinic_id=abc", "/doctors?polyclinic_id=-1", "/schedules?doctor_id=0", "/schedules?polyclinic_id=abc", "/schedules?doctor_id=9999999999999999999999", "/schedules?date=2099-02-30", "/schedules?from=not-a-date", "/schedules?to=2099-13-01", "/schedules?date=" + url.QueryEscape("2099-01-02' OR true--")} {
			t.Run(path, func(t *testing.T) {
				request(t, "GET", path, "admin", nil, 400, "BAD_REQUEST")
			})
		}
	})
}
