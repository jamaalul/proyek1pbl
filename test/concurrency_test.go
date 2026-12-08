package test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jamaalul/proyek1pbl/app/model"
	"github.com/jamaalul/proyek1pbl/app/repository"
	"github.com/jamaalul/proyek1pbl/app/service"
	"github.com/jamaalul/proyek1pbl/config"
	"github.com/jamaalul/proyek1pbl/helper"
	"github.com/jamaalul/proyek1pbl/route"
)

// TestConcurrentAppointmentBooking verifies PRD §13.2 Scenario 1:
// quota 10, 50 parallel POST /appointments from 50 distinct patients ->
// exactly 10 x 201 with unique queue numbers 1..10, 40 x 409 QUOTA_FULL.
//
// Set TEST_DATABASE_URL (e.g. postgres://postgres:@localhost:5432/4_sehat_5_haji_test_db?sslmode=disable) to run.
func TestConcurrentAppointmentBooking(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping concurrency integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	defer pool.Close()

	// Clean tables
	if _, err := pool.Exec(ctx, `TRUNCATE prescriptions, medical_records, appointments, doctor_schedules, doctors, polyclinics, users RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	// Seed polyclinic, doctor, schedule (quota 10), and 50 patients
	var polyID, docUserID, docID, schedID int64
	if err := pool.QueryRow(ctx, `INSERT INTO polyclinics (name) VALUES ('Poli Concurrency') RETURNING id`).Scan(&polyID); err != nil {
		t.Fatalf("insert poly: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (full_name, email, password_hash, role) VALUES ('Dr. Concurrency', 'doc.conc@test.local', 'hash', 'dokter') RETURNING id`).Scan(&docUserID); err != nil {
		t.Fatalf("insert doc user: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO doctors (user_id, polyclinic_id) VALUES ($1, $2) RETURNING id`, docUserID, polyID).Scan(&docID); err != nil {
		t.Fatalf("insert doctor: %v", err)
	}

	futureDate := time.Now().AddDate(0, 0, 7).Format("2006-01-02")
	if err := pool.QueryRow(ctx, `INSERT INTO doctor_schedules (doctor_id, practice_date, start_time, end_time, quota) VALUES ($1, $2::date, '09:00', '12:00', 10) RETURNING id`, docID, futureDate).Scan(&schedID); err != nil {
		t.Fatalf("insert schedule: %v", err)
	}

	jwtMgr := helper.NewJWTManager("testsecretkey_min32characters_12345", "4-sehat-5-haji", time.Hour)
	perms := helper.NewPermissionSet(helper.DefaultClinicPermissions())
	txMgr := repository.NewTxManager(pool)
	apptSvc := service.NewAppointmentService(
		repository.NewAppointmentRepository(pool),
		repository.NewClinicRepository(pool),
		repository.NewUserRepository(pool),
		txMgr,
		nil,
	)

	app := config.NewApp()
	route.RegisterAppointmentRoutes(app.Group("/api/v1"), apptSvc, jwtMgr, perms)

	const totalPatients = 50
	tokens := make([]string, totalPatients)
	for i := 0; i < totalPatients; i++ {
		var uid int64
		email := fmt.Sprintf("patient_%d@test.local", i)
		if err := pool.QueryRow(ctx, `INSERT INTO users (full_name, email, password_hash, role) VALUES ($1, $2, 'hash', 'pasien') RETURNING id`, fmt.Sprintf("Patient %d", i), email).Scan(&uid); err != nil {
			t.Fatalf("insert patient %d: %v", i, err)
		}
		tok, err := jwtMgr.GenerateTokenFor(uid, email, "pasien")
		if err != nil {
			t.Fatalf("token %d: %v", i, err)
		}
		tokens[i] = tok
	}

	var okCount, fullCount, otherCount atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})

	for i := 0; i < totalPatients; i++ {
		wg.Add(1)
		go func(token string) {
			defer wg.Done()
			<-start
			body, _ := json.Marshal(model.CreateAppointmentRequest{ScheduleID: schedID})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/appointments", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+token)

			resp, err := app.Test(req, 15000)
			if err != nil {
				otherCount.Add(1)
				return
			}
			defer resp.Body.Close()

			switch resp.StatusCode {
			case http.StatusCreated:
				okCount.Add(1)
			case http.StatusConflict:
				fullCount.Add(1)
			default:
				otherCount.Add(1)
			}
		}(tokens[i])
	}

	close(start)
	wg.Wait()

	if okCount.Load() != 10 || fullCount.Load() != 40 || otherCount.Load() != 0 {
		t.Fatalf("got 201=%d 409=%d other=%d, want 201=10 409=40 other=0", okCount.Load(), fullCount.Load(), otherCount.Load())
	}

	var maxQueue, countRows int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*), COALESCE(MAX(queue_number), 0) FROM appointments WHERE schedule_id = $1`, schedID).Scan(&countRows, &maxQueue); err != nil {
		t.Fatalf("query appointments: %v", err)
	}
	if countRows != 10 || maxQueue != 10 {
		t.Fatalf("db count=%d max_queue=%d, want 10 and 10", countRows, maxQueue)
	}
}
