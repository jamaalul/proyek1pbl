package route_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jamaalul/proyek1pbl/app/service"
	"github.com/jamaalul/proyek1pbl/config"
	"github.com/jamaalul/proyek1pbl/helper"
	"github.com/jamaalul/proyek1pbl/route"
)

func TestTransactionAndMedicalRoutes_Permissions(t *testing.T) {
	app := config.NewApp()
	jwtMgr := helper.NewJWTManager("testsecretkey_min32characters_12345", "test-issuer", time.Hour)
	perms := helper.NewPermissionSet(helper.DefaultClinicPermissions())

	apptSvc := service.NewAppointmentService(nil, nil, nil, nil, nil)
	medSvc := service.NewMedicalRecordService(nil, nil, nil, nil)

	v1 := app.Group("/api/v1")
	route.RegisterAppointmentRoutes(v1, apptSvc, jwtMgr, perms)
	route.RegisterMedicalRoutes(v1, medSvc, jwtMgr, perms)

	adminTok, _ := jwtMgr.GenerateTokenFor(1, "admin@test.com", "admin")
	pasienTok, _ := jwtMgr.GenerateTokenFor(2, "pasien@test.com", "pasien")
	dokterTok, _ := jwtMgr.GenerateTokenFor(3, "dokter@test.com", "dokter")

	cases := []struct {
		name       string
		method     string
		path       string
		token      string
		body       string
		wantStatus int
	}{
		{"UnauthAppointments", http.MethodPost, "/api/v1/appointments", "", `{"schedule_id":1}`, http.StatusUnauthorized},
		{"AdminCannotBook", http.MethodPost, "/api/v1/appointments", adminTok, `{"schedule_id":1}`, http.StatusForbidden},
		{"DoctorCannotBook", http.MethodPost, "/api/v1/appointments", dokterTok, `{"schedule_id":1}`, http.StatusForbidden},
		{"PatientCannotListAllAppointments", http.MethodGet, "/api/v1/appointments", pasienTok, "", http.StatusForbidden},
		{"PatientCannotUpdateStatus", http.MethodPatch, "/api/v1/appointments/1/status", pasienTok, `{"status":"arrived"}`, http.StatusForbidden},
		{"PatientCannotViewDoctorQueue", http.MethodGet, "/api/v1/doctor/queue", pasienTok, "", http.StatusForbidden},
		{"PatientCannotCreateMedicalRecord", http.MethodPost, "/api/v1/medical-records", pasienTok, `{"appointment_id":1,"diagnosis":"flu"}`, http.StatusForbidden},
		{"AdminCannotCreateMedicalRecord", http.MethodPost, "/api/v1/medical-records", adminTok, `{"appointment_id":1,"diagnosis":"flu"}`, http.StatusForbidden},
		{"AdminCannotReadMedicalRecord", http.MethodGet, "/api/v1/medical-records/1", adminTok, "", http.StatusForbidden},
		{"PatientCannotAddPrescription", http.MethodPost, "/api/v1/medical-records/1/prescriptions", pasienTok, `{"medication_name":"Paracetamol"}`, http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var bodyReader *bytes.Reader
			if tc.body != "" {
				bodyReader = bytes.NewReader([]byte(tc.body))
			} else {
				bodyReader = bytes.NewReader(nil)
			}
			req := httptest.NewRequest(tc.method, tc.path, bodyReader)
			req.Header.Set("Content-Type", "application/json")
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			if resp.StatusCode != tc.wantStatus {
				t.Errorf("%s status = %d, want %d", tc.name, resp.StatusCode, tc.wantStatus)
			}
		})
	}
}
