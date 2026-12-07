package service_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jamaalul/proyek1pbl/app/model"
	"github.com/jamaalul/proyek1pbl/app/service"
	"github.com/jamaalul/proyek1pbl/config"
)

func TestClinicService_Validations(t *testing.T) {
	app := config.NewApp()
	svc := service.NewClinicService(nil, nil)

	app.Post("/schedules", svc.CreateSchedule)
	app.Put("/schedules/:id", svc.UpdateSchedule)

	t.Run("CreateSchedule_PastDateRejected", func(t *testing.T) {
		reqBody, _ := json.Marshal(model.CreateScheduleRequest{
			DoctorID:     1,
			PracticeDate: "2020-01-01",
			StartTime:    "09:00",
			EndTime:      "12:00",
			Quota:        10,
		})

		req := httptest.NewRequest(http.MethodPost, "/schedules", bytes.NewReader(reqBody))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}

		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusUnprocessableEntity)
		}
	})

	t.Run("CreateSchedule_EndBeforeStartRejected", func(t *testing.T) {
		loc, _ := time.LoadLocation("Asia/Jakarta")
		futureDate := time.Now().In(loc).AddDate(0, 0, 7).Format("2006-01-02")

		reqBody, _ := json.Marshal(model.CreateScheduleRequest{
			DoctorID:     1,
			PracticeDate: futureDate,
			StartTime:    "14:00",
			EndTime:      "10:00",
			Quota:        10,
		})

		req := httptest.NewRequest(http.MethodPost, "/schedules", bytes.NewReader(reqBody))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}

		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusUnprocessableEntity)
		}
	})

	t.Run("CreateSchedule_QuotaZeroRejected", func(t *testing.T) {
		loc, _ := time.LoadLocation("Asia/Jakarta")
		futureDate := time.Now().In(loc).AddDate(0, 0, 7).Format("2006-01-02")

		reqBody, _ := json.Marshal(model.CreateScheduleRequest{
			DoctorID:     1,
			PracticeDate: futureDate,
			StartTime:    "09:00",
			EndTime:      "12:00",
			Quota:        0,
		})

		req := httptest.NewRequest(http.MethodPost, "/schedules", bytes.NewReader(reqBody))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}

		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusUnprocessableEntity)
		}
	})

	t.Run("UpdateSchedule_InvalidIDRejected", func(t *testing.T) {
		reqBody, _ := json.Marshal(model.UpdateScheduleRequest{})
		req := httptest.NewRequest(http.MethodPut, "/schedules/invalid-id", bytes.NewReader(reqBody))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}

		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
		}
	})
}

func TestClinicService_InvalidInputNeverUsesDatabase(t *testing.T) {
	// Nil dependencies make any database access fail instead of masking late validation.
	svc := service.NewClinicService(nil, nil)
	app := config.NewApp()
	app.Post("/schedules", svc.CreateSchedule)
	app.Put("/schedules/:id", svc.UpdateSchedule)
	app.Get("/schedules", svc.ListSchedules)
	app.Get("/doctors", svc.ListDoctors)
	for _, tc := range []struct {
		name, method, path, body string
		status                   int
	}{
		{"invalid date", "POST", "/schedules", `{"doctor_id":1,"practice_date":"2099-02-30","start_time":"09:00","end_time":"10:00","quota":2}`, 422},
		{"invalid hour", "POST", "/schedules", `{"doctor_id":1,"practice_date":"2099-01-02","start_time":"25:00","end_time":"26:00","quota":2}`, 422},
		{"invalid minute", "POST", "/schedules", `{"doctor_id":1,"practice_date":"2099-01-02","start_time":"09:70","end_time":"10:00","quota":2}`, 422},
		{"invalid update hour", "PUT", "/schedules/1", `{"end_time":"25:00"}`, 422},
		{"invalid update minute", "PUT", "/schedules/1", `{"start_time":"09:70"}`, 422},
		{"invalid doctor filter", "GET", "/doctors?polyclinic_id=abc", "", 400},
		{"invalid schedule filter", "GET", "/schedules?doctor_id=-1", "", 400},
		{"invalid date filter", "GET", "/schedules?date=2099-02-30", "", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.status {
				t.Fatalf("HTTP=%d want=%d", resp.StatusCode, tc.status)
			}
		})
	}
}
