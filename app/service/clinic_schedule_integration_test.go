package service_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jamaalul/proyek1pbl/app/model"
	"github.com/jamaalul/proyek1pbl/app/repository"
	"github.com/jamaalul/proyek1pbl/app/service"
	"github.com/jamaalul/proyek1pbl/config"
	"github.com/jamaalul/proyek1pbl/internal/testguard"
)

func TestUpdateSchedule_Postgres(t *testing.T) {
	dsn := os.Getenv("P3B_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("P3B_TEST_DATABASE_URL not set; disposable PostgreSQL required")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid P3B test database configuration")
	}
	if cfg.ConnConfig.Database != "p3b_schedule_verify" || cfg.ConnConfig.Host != "127.0.0.1" {
		t.Fatal("P3B tests require the dedicated loopback database p3b_schedule_verify")
	}
	cfg.ConnConfig.RuntimeParams["application_name"] = "p3b-schedule-update"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal("cannot create P3B pool")
	}
	t.Cleanup(pool.Close)
	if err := testguard.Postgres(ctx, pool); err != nil {
		t.Fatal(err)
	}
	exec := func(db repository.DBTX, sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	files, err := filepath.Glob("../../migrations/*.up.sql")
	if err != nil || len(files) != 8 {
		t.Fatal("expected eight migration files")
	}
	for _, file := range files {
		sql, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		exec(pool, string(sql))
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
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
	exec(pool, `
		INSERT INTO users(id,full_name,email,password_hash,role) VALUES
		(1,'P3B Doctor','doctor@example.test','x','dokter'),
		(2,'P3B Patient','patient@example.test','x','pasien'),
		(3,'P3B Patient 2','patient2@example.test','x','pasien');
		INSERT INTO polyclinics(id,name) VALUES (1,'P3B Clinic');
		INSERT INTO doctors(id,user_id,polyclinic_id) VALUES (1,1,1);
		INSERT INTO doctor_schedules(id,doctor_id,practice_date,start_time,end_time,quota)
		VALUES (1,1,'2099-01-02','09:00','10:00',2);
		INSERT INTO appointments(patient_id,schedule_id,queue_number) VALUES (2,1,1);`)
	repo := repository.NewClinicRepository(pool)
	svc := service.NewClinicService(repo, repository.NewTxManager(pool))
	app := config.NewApp()
	app.Put("/schedules/:id", svc.UpdateSchedule)
	type result struct {
		status int
		body   string
		err    error
	}
	request := func(id, body string) result {
		req := httptest.NewRequest(http.MethodPut, "/schedules/"+id, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, 10000)
		if err != nil {
			return result{err: err}
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		return result{resp.StatusCode, string(data), err}
	}
	assertStatus := func(t *testing.T, got result, status int, code string) {
		t.Helper()
		if got.err != nil || got.status != status || (code != "" && !strings.Contains(got.body, `"code":"`+code+`"`)) {
			t.Fatalf("response=%+v, want HTTP %d code=%s", got, status, code)
		}
	}
	// Observe an actual lock wait, not elapsed time, before releasing the blocker.
	waitBlocked := func(t *testing.T, blocker pgx.Tx) {
		t.Helper()
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			var waiting bool
			err := pool.QueryRow(ctx, `SELECT EXISTS (
				SELECT 1 FROM pg_stat_activity
				WHERE application_name='p3b-schedule-update'
				AND $1::int = ANY(pg_blocking_pids(pid)))`, int32(blocker.Conn().PgConn().PID())).Scan(&waiting)
			if err != nil {
				t.Fatal(err)
			}
			if waiting {
				return
			}
			select {
			case <-deadline.C:
				t.Fatal("schedule request never blocked on the held row lock")
			case <-tick.C:
			}
		}
	}

	t.Run("booking commits before quota reduction", func(t *testing.T) {
		booking, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer booking.Rollback(ctx)
		// SQL simulation of Person 3's STEPS.md lock/count/insert protocol.
		schedule, err := repo.GetScheduleForUpdate(ctx, booking, 1)
		if err != nil {
			t.Fatal(err)
		}
		count, err := repo.CountActiveBookingsBySchedule(ctx, booking, 1)
		if err != nil || count >= schedule.Quota {
			t.Fatalf("booking count=%d quota=%d err=%v", count, schedule.Quota, err)
		}
		exec(booking, "INSERT INTO appointments(patient_id,schedule_id,queue_number) VALUES (3,1,2)")
		done := make(chan result, 1)
		go func() { done <- request("1", `{"quota":1}`) }()
		waitBlocked(t, booking)
		if err := booking.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		got := <-done
		saved, err := repo.GetScheduleByID(ctx, nil, 1)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("HTTP=%d quota=%d active=%d", got.status, saved.Quota, saved.BookedCount)
		assertStatus(t, got, http.StatusConflict, "QUOTA_BELOW_BOOKED")
		if saved.Quota != 2 || saved.BookedCount != 2 {
			t.Fatalf("quota=%d booked=%d, want 2/2", saved.Quota, saved.BookedCount)
		}
	})
	t.Run("concurrent field update is preserved", func(t *testing.T) {
		exec(pool, "UPDATE doctor_schedules SET quota=2 WHERE id=1")
		first, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer first.Rollback(ctx)
		schedule, err := repo.GetScheduleForUpdate(ctx, first, 1)
		if err != nil {
			t.Fatal(err)
		}
		schedule.StartTime = "09:30"
		if err := repo.UpdateSchedule(ctx, first, schedule); err != nil {
			t.Fatal(err)
		}
		done := make(chan result, 1)
		go func() { done <- request("1", `{"end_time":"11:00"}`) }()
		waitBlocked(t, first)
		if err := first.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		got := <-done
		assertStatus(t, got, http.StatusOK, "")
		saved, err := repo.GetScheduleByID(ctx, nil, 1)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("start=%s end=%s", saved.StartTime, saved.EndTime)
		if saved.StartTime != "09:30" || saved.EndTime != "11:00" {
			t.Fatalf("lost update: start=%s end=%s", saved.StartTime, saved.EndTime)
		}
	})
	t.Run("response and error contracts", func(t *testing.T) {
		exec(pool, "UPDATE appointments SET status='cancelled' WHERE patient_id=3")
		got := request("1", `{"quota":1}`)
		assertStatus(t, got, http.StatusOK, "")
		var response struct {
			Success bool                 `json:"success"`
			Data    model.DoctorSchedule `json:"data"`
		}
		if err := json.Unmarshal([]byte(got.body), &response); err != nil {
			t.Fatal(err)
		}
		if !response.Success || response.Data.DoctorName != "P3B Doctor" || response.Data.PolyclinicName != "P3B Clinic" || response.Data.BookedCount != 1 || response.Data.RemainingQuota != 0 {
			t.Fatalf("response metadata/counters changed: %+v", response)
		}
		// A subsequent booking using the same lock protocol observes the reduced quota.
		booking, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer booking.Rollback(ctx)
		schedule, err := repo.GetScheduleForUpdate(ctx, booking, 1)
		if err != nil {
			t.Fatal(err)
		}
		count, err := repo.CountActiveBookingsBySchedule(ctx, booking, 1)
		if err != nil || count != schedule.Quota {
			t.Fatalf("booking must see full reduced quota: count=%d quota=%d err=%v", count, schedule.Quota, err)
		}
		if err := booking.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		assertStatus(t, request("999", `{"quota":1}`), http.StatusNotFound, "NOT_FOUND")
		assertStatus(t, request("1", `{"quota":0}`), http.StatusUnprocessableEntity, "VALIDATION_ERROR")
		assertStatus(t, request("1", `{"end_time":"08:00"}`), http.StatusUnprocessableEntity, "VALIDATION_ERROR")
		exec(pool, `INSERT INTO doctor_schedules(id,doctor_id,practice_date,start_time,end_time,quota)
			VALUES (2,1,'2099-01-02','11:00','12:00',2)`)
		assertStatus(t, request("1", `{"end_time":"11:30"}`), http.StatusConflict, "SCHEDULE_OVERLAP")
		saved, err := repo.GetScheduleByID(ctx, nil, 1)
		if err != nil || saved.EndTime != "11:00" || saved.Quota != 1 {
			t.Fatalf("failed updates changed schedule: %+v err=%v", saved, err)
		}
	})
}
