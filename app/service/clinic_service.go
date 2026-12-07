package service

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jamaalul/proyek1pbl/app/model"
	"github.com/jamaalul/proyek1pbl/app/repository"
	"github.com/jamaalul/proyek1pbl/helper"
)

type ClinicService struct {
	clinicRepo repository.ClinicRepository
	txMgr      *repository.TxManager
}

func NewClinicService(clinicRepo repository.ClinicRepository, txMgr *repository.TxManager) *ClinicService {
	return &ClinicService{
		clinicRepo: clinicRepo,
		txMgr:      txMgr,
	}
}

// --- Polyclinic Handlers ---

func (s *ClinicService) CreatePolyclinic(c *fiber.Ctx) error {
	var req model.CreatePolyclinicRequest
	if err := helper.ParseAndValidate(c, &req); err != nil {
		return err
	}

	poly := &model.Polyclinic{
		Name:        req.Name,
		Description: req.Description,
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	if err := s.clinicRepo.CreatePolyclinic(ctx, nil, poly); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return helper.ErrConflict("CONFLICT", "Nama poliklinik sudah ada")
		}
		return helper.ErrInternal(err)
	}

	location := fmt.Sprintf("/api/v1/polyclinics/%d", poly.ID)
	return helper.Created(c, "Poliklinik berhasil dibuat", poly, location)
}

func (s *ClinicService) ListPolyclinics(c *fiber.Ctx) error {
	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	list, err := s.clinicRepo.ListPolyclinics(ctx, nil)
	if err != nil {
		return helper.ErrInternal(err)
	}

	return helper.Success(c, fiber.StatusOK, "Daftar poliklinik berhasil diambil", list)
}

// --- Doctor Handlers ---

func (s *ClinicService) CreateDoctor(c *fiber.Ctx) error {
	var req model.CreateDoctorRequest
	if err := helper.ParseAndValidate(c, &req); err != nil {
		return err
	}

	hash, err := helper.HashPassword(req.Password)
	if err != nil {
		return helper.ErrInternal(err)
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	doctor := &model.Doctor{
		FullName:       req.FullName,
		Email:          req.Email,
		PolyclinicID:   req.PolyclinicID,
		Specialization: req.Specialization,
	}

	// Buat user dan profile dokter dalam satu transaksi atomik (PRD §9.6)
	err = s.txMgr.WithTx(ctx, func(tx repository.DBTX) error {
		userID, userErr := s.clinicRepo.CreateDoctorUser(ctx, tx, req.FullName, req.Email, hash)
		if userErr != nil {
			return userErr
		}

		doctor.UserID = userID
		return s.clinicRepo.CreateDoctor(ctx, tx, doctor)
	})

	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			if pgErr.Code == "23505" {
				return helper.ErrConflict("EMAIL_TAKEN", "Email sudah terdaftar")
			}
			if pgErr.Code == "23503" {
				return helper.ErrNotFound("Poliklinik tidak ditemukan")
			}
		}
		return helper.ErrInternal(err)
	}

	location := fmt.Sprintf("/api/v1/doctors/%d", doctor.ID)
	return helper.Created(c, "Dokter berhasil dibuat", doctor, location)
}

func (s *ClinicService) ListDoctors(c *fiber.Ctx) error {
	polyclinicID, err := clinicQueryID(c, "polyclinic_id")
	if err != nil {
		return err
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	list, err := s.clinicRepo.ListDoctors(ctx, nil, polyclinicID)
	if err != nil {
		return helper.ErrInternal(err)
	}

	return helper.Success(c, fiber.StatusOK, "Daftar dokter berhasil diambil", list)
}

// --- Schedule Handlers ---

func (s *ClinicService) CreateSchedule(c *fiber.Ctx) error {
	var req model.CreateScheduleRequest
	if err := helper.ParseAndValidate(c, &req); err != nil {
		return err
	}

	if req.Quota <= 0 {
		return helper.ErrUnprocessable("VALIDATION_ERROR", "Kuota harus lebih besar dari 0")
	}

	if err := validateScheduleTimes(req.StartTime, req.EndTime); err != nil {
		return err
	}
	practiceDate, err := time.Parse("2006-01-02", req.PracticeDate)
	if err != nil || practiceDate.Format("2006-01-02") != req.PracticeDate {
		return helper.ErrUnprocessable("VALIDATION_ERROR", "Tanggal praktik harus berupa tanggal valid dengan format YYYY-MM-DD")
	}

	// Validasi tanggal tidak boleh di masa lalu berdasarkan waktu Asia/Jakarta (PRD Decision #14 & FR-MASTER-3)
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		loc = time.FixedZone("Asia/Jakarta", 7*3600)
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if practiceDate.Before(today) {
		return helper.ErrUnprocessable("VALIDATION_ERROR", "Tanggal praktik tidak boleh di masa lalu")
	}

	schedule := &model.DoctorSchedule{
		DoctorID:       req.DoctorID,
		PracticeDate:   req.PracticeDate,
		StartTime:      req.StartTime,
		EndTime:        req.EndTime,
		Quota:          req.Quota,
		RemainingQuota: req.Quota,
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	if err := s.clinicRepo.CreateSchedule(ctx, nil, schedule); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			if pgErr.Code == "23P01" || pgErr.Code == "23505" {
				return helper.ErrConflict("SCHEDULE_OVERLAP", "Jadwal dokter bentrok dengan jadwal yang sudah ada")
			}
			if pgErr.Code == "23503" {
				return helper.ErrNotFound("Dokter tidak ditemukan")
			}
			if pgErr.Code == "23514" {
				return helper.ErrUnprocessable("VALIDATION_ERROR", "Validasi aturan jadwal gagal")
			}
		}
		return helper.ErrInternal(err)
	}

	location := fmt.Sprintf("/api/v1/schedules/%d", schedule.ID)
	return helper.Created(c, "Jadwal dokter berhasil dibuat", schedule, location)
}

func (s *ClinicService) ListSchedules(c *fiber.Ctx) error {
	doctorID, err := clinicQueryID(c, "doctor_id")
	if err != nil {
		return err
	}

	polyclinicID, err := clinicQueryID(c, "polyclinic_id")
	if err != nil {
		return err
	}

	date := c.Query("date")
	from := c.Query("from")
	to := c.Query("to")
	for _, value := range []string{date, from, to} {
		if value == "" {
			continue
		}
		parsed, err := time.Parse("2006-01-02", value)
		if err != nil || parsed.Format("2006-01-02") != value {
			return helper.ErrBadRequest("BAD_REQUEST", "Filter tanggal harus berupa tanggal valid dengan format YYYY-MM-DD")
		}
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	list, err := s.clinicRepo.ListSchedules(ctx, nil, doctorID, polyclinicID, date, from, to)
	if err != nil {
		return helper.ErrInternal(err)
	}

	return helper.Success(c, fiber.StatusOK, "Daftar jadwal dokter berhasil diambil", list)
}

func (s *ClinicService) UpdateSchedule(c *fiber.Ctx) error {
	id, ok := helper.ParamID64(c)
	if !ok {
		return helper.ErrBadRequest("BAD_REQUEST", "ID jadwal tidak valid")
	}

	var req model.UpdateScheduleRequest
	if err := helper.ParseAndValidate(c, &req); err != nil {
		return err
	}
	for _, value := range []*string{req.StartTime, req.EndTime} {
		if value != nil {
			if _, err := parseScheduleTime(*value); err != nil {
				return err
			}
		}
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	var existing *model.DoctorSchedule
	err := s.txMgr.WithTx(ctx, func(tx repository.DBTX) error {
		// Gunakan lock jadwal yang sama dengan booking sebelum membaca atau mengubah data.
		schedule, err := s.clinicRepo.GetScheduleForUpdate(ctx, tx, id)
		if err != nil {
			return err
		}

		if req.Quota != nil {
			if *req.Quota <= 0 {
				return helper.ErrUnprocessable("VALIDATION_ERROR", "Kuota harus lebih besar dari 0")
			}

			activeBookings, err := s.clinicRepo.CountActiveBookingsBySchedule(ctx, tx, id)
			if err != nil {
				return err
			}

			if *req.Quota < activeBookings {
				return helper.ErrConflict("QUOTA_BELOW_BOOKED", "Kuota tidak boleh lebih kecil dari jumlah reservasi aktif")
			}
			schedule.Quota = *req.Quota
		}

		if req.StartTime != nil {
			schedule.StartTime = *req.StartTime
		}
		if req.EndTime != nil {
			schedule.EndTime = *req.EndTime
		}

		if err := validateScheduleTimes(schedule.StartTime, schedule.EndTime); err != nil {
			return err
		}

		if err := s.clinicRepo.UpdateSchedule(ctx, tx, schedule); err != nil {
			return err
		}
		existing, err = s.clinicRepo.GetScheduleByID(ctx, tx, id)
		return err
	})
	if err != nil {
		var appErr *helper.AppError
		if errors.As(err, &appErr) {
			return appErr
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return helper.ErrNotFound("Jadwal tidak ditemukan")
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			if pgErr.Code == "23P01" || pgErr.Code == "23505" {
				return helper.ErrConflict("SCHEDULE_OVERLAP", "Jadwal dokter bentrok dengan jadwal yang sudah ada")
			}
			if pgErr.Code == "23514" {
				return helper.ErrUnprocessable("VALIDATION_ERROR", "Validasi aturan jadwal gagal")
			}
		}
		return helper.ErrInternal(err)
	}

	return helper.Success(c, fiber.StatusOK, "Jadwal dokter berhasil diperbarui", existing)
}

func clinicQueryID(c *fiber.Ctx, name string) (*int64, error) {
	value := c.Query(name)
	if value == "" {
		return nil, nil
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return nil, helper.ErrBadRequest("BAD_REQUEST", name+" harus berupa ID positif")
	}
	return &id, nil
}

func parseScheduleTime(value string) (time.Time, error) {
	parsed, err := time.Parse("15:04", value)
	if err != nil || parsed.Format("15:04") != value {
		return time.Time{}, helper.ErrUnprocessable("VALIDATION_ERROR", "Waktu harus valid dengan format HH:MM")
	}
	return parsed, nil
}

func validateScheduleTimes(start, end string) error {
	startTime, err := parseScheduleTime(start)
	if err != nil {
		return err
	}
	endTime, err := parseScheduleTime(end)
	if err != nil {
		return err
	}
	if !endTime.After(startTime) {
		return helper.ErrUnprocessable("VALIDATION_ERROR", "Jam selesai harus setelah jam mulai")
	}
	return nil
}
