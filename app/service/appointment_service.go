package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jamaalul/proyek1pbl/app/model"
	"github.com/jamaalul/proyek1pbl/app/repository"
	"github.com/jamaalul/proyek1pbl/helper"
)

var validAppointmentTransitions = map[model.AppointmentStatus][]model.AppointmentStatus{
	model.StatusBooked:         {model.StatusArrived, model.StatusNoShow, model.StatusCancelled},
	model.StatusArrived:        {model.StatusInConsultation, model.StatusCancelled},
	model.StatusInConsultation: {}, // completed is system-only via medical record creation
}

type AppointmentService struct {
	apptRepo    repository.AppointmentRepository
	clinicRepo  repository.ClinicRepository
	userRepo    repository.UserRepository
	txMgr       *repository.TxManager
	asynqClient *asynq.Client
}

func NewAppointmentService(
	apptRepo repository.AppointmentRepository,
	clinicRepo repository.ClinicRepository,
	userRepo repository.UserRepository,
	txMgr *repository.TxManager,
	asynqClient *asynq.Client,
) *AppointmentService {
	return &AppointmentService{
		apptRepo:    apptRepo,
		clinicRepo:  clinicRepo,
		userRepo:    userRepo,
		txMgr:       txMgr,
		asynqClient: asynqClient,
	}
}

func jakartaLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		return time.FixedZone("Asia/Jakarta", 7*3600)
	}
	return loc
}

func (s *AppointmentService) Create(c *fiber.Ctx) error {
	var req model.CreateAppointmentRequest
	if err := helper.ParseAndValidate(c, &req); err != nil {
		return err
	}

	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.ErrUnauthorized("UNAUTHORIZED", "Sesi autentikasi diperlukan")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	var appt *model.Appointment
	var sched *model.DoctorSchedule

	err := s.txMgr.WithTx(ctx, func(tx repository.DBTX) error {
		var err error
		sched, err = s.clinicRepo.GetScheduleForUpdate(ctx, tx, req.ScheduleID)
		if err != nil {
			return err
		}

		// Cek apakah jadwal sudah lewat (Asia/Jakarta)
		loc := jakartaLocation()
		endDT, parseErr := time.ParseInLocation("2006-01-02 15:04", sched.PracticeDate+" "+sched.EndTime, loc)
		if parseErr == nil && !endDT.After(time.Now().In(loc)) {
			return helper.ErrUnprocessable("SCHEDULE_NOT_BOOKABLE", "Jadwal praktik sudah berakhir")
		}

		activeCount, err := s.clinicRepo.CountActiveBookingsBySchedule(ctx, tx, req.ScheduleID)
		if err != nil {
			return err
		}
		if activeCount >= sched.Quota {
			return helper.ErrConflict("QUOTA_FULL", "Kuota jadwal sudah penuh")
		}

		nextQueue, err := s.apptRepo.GetNextQueueNumber(ctx, tx, req.ScheduleID)
		if err != nil {
			return err
		}

		appt = &model.Appointment{
			PatientID:   user.UserID,
			ScheduleID:  req.ScheduleID,
			Schedule:    sched,
			QueueNumber: nextQueue,
			Status:      model.StatusBooked,
		}

		return s.apptRepo.Create(ctx, tx, appt)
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
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return helper.ErrConflict("DUPLICATE_APPOINTMENT", "Anda sudah memiliki reservasi aktif pada jadwal ini")
		}
		return helper.ErrInternal(err)
	}

	// Best-effort post-commit email confirmation task (FR-ASYNC)
	s.enqueueConfirmation(ctx, user.UserID, user.Email, appt, sched)

	location := fmt.Sprintf("/api/v1/appointments/%d", appt.ID)
	return helper.Created(c, "Appointment created", appt, location)
}

func (s *AppointmentService) enqueueConfirmation(ctx context.Context, userID int64, email string, appt *model.Appointment, sched *model.DoctorSchedule) {
	if s.asynqClient == nil || appt == nil || sched == nil {
		return
	}

	patientName := email
	if s.userRepo != nil {
		if u, err := s.userRepo.GetByID(ctx, nil, userID); err == nil {
			patientName = u.FullName
			if email == "" {
				email = u.Email
			}
		}
	}

	task, err := model.NewAppointmentConfirmationTask(model.AppointmentConfirmationPayload{
		AppointmentID: appt.ID,
		PatientEmail:  email,
		PatientName:   patientName,
		QueueNumber:   appt.QueueNumber,
		PracticeDate:  sched.PracticeDate,
	})
	if err != nil {
		log.Printf("[PERINGATAN] Gagal membuat task konfirmasi: %v\n", err)
		return
	}

	if _, err := s.asynqClient.EnqueueContext(ctx, task); err != nil {
		log.Printf("[PERINGATAN] Gagal mengirim task konfirmasi ke Asynq: %v\n", err)
	}
}

func (s *AppointmentService) ListMy(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.ErrUnauthorized("UNAUTHORIZED", "Sesi autentikasi diperlukan")
	}

	var statusFilter *string
	if st := c.Query("status"); st != "" {
		statusFilter = &st
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	list, err := s.apptRepo.ListByPatient(ctx, nil, user.UserID, statusFilter)
	if err != nil {
		return helper.ErrInternal(err)
	}

	return helper.Success(c, fiber.StatusOK, "Daftar reservasi berhasil diambil", list)
}

func (s *AppointmentService) Cancel(c *fiber.Ctx) error {
	id, ok := helper.ParamID64(c)
	if !ok {
		return helper.ErrBadRequest("BAD_REQUEST", "ID reservasi tidak valid")
	}

	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.ErrUnauthorized("UNAUTHORIZED", "Sesi autentikasi diperlukan")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	var appt *model.Appointment
	err := s.txMgr.WithTx(ctx, func(tx repository.DBTX) error {
		var err error
		appt, err = s.apptRepo.GetByIDForUpdate(ctx, tx, id)
		if err != nil {
			return err
		}

		if appt.PatientID != user.UserID {
			return helper.ErrForbidden("Anda tidak memiliki akses untuk membatalkan reservasi ini")
		}

		if appt.Status != model.StatusBooked {
			return helper.ErrConflict("INVALID_STATUS_TRANSITION", "Hanya reservasi berstatus booked yang dapat dibatalkan")
		}

		if err := s.apptRepo.UpdateStatus(ctx, tx, id, model.StatusCancelled); err != nil {
			return err
		}
		appt.Status = model.StatusCancelled
		return nil
	})

	if err != nil {
		var appErr *helper.AppError
		if errors.As(err, &appErr) {
			return appErr
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return helper.ErrNotFound("Reservasi tidak ditemukan")
		}
		return helper.ErrInternal(err)
	}

	return helper.Success(c, fiber.StatusOK, "Reservasi berhasil dibatalkan", appt)
}

func (s *AppointmentService) ListAll(c *fiber.Ctx) error {
	scheduleID, err := parseOptionalQueryID(c, "schedule_id")
	if err != nil {
		return err
	}
	doctorID, err := parseOptionalQueryID(c, "doctor_id")
	if err != nil {
		return err
	}

	var datePtr, statusPtr *string
	if d := c.Query("date"); d != "" {
		if parsed, parseErr := time.Parse("2006-01-02", d); parseErr != nil || parsed.Format("2006-01-02") != d {
			return helper.ErrBadRequest("BAD_REQUEST", "Filter date harus berformat YYYY-MM-DD")
		}
		datePtr = &d
	}
	if st := c.Query("status"); st != "" {
		statusPtr = &st
	}

	page, limit := parsePagination(c)

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	list, total, err := s.apptRepo.ListAll(ctx, nil, scheduleID, doctorID, datePtr, statusPtr, page, limit)
	if err != nil {
		return helper.ErrInternal(err)
	}

	return helper.SuccessList(c, "Daftar semua reservasi berhasil diambil", list, &model.Meta{
		Page:  page,
		Limit: limit,
		Total: total,
	})
}

func (s *AppointmentService) UpdateStatus(c *fiber.Ctx) error {
	id, ok := helper.ParamID64(c)
	if !ok {
		return helper.ErrBadRequest("BAD_REQUEST", "ID reservasi tidak valid")
	}

	var req model.UpdateAppointmentStatusRequest
	if err := helper.ParseAndValidate(c, &req); err != nil {
		return err
	}

	if !isValidAppointmentStatus(req.Status) {
		return helper.ErrUnprocessable("VALIDATION_ERROR", "Status appointment tidak valid", "status")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	var appt *model.Appointment
	err := s.txMgr.WithTx(ctx, func(tx repository.DBTX) error {
		var err error
		appt, err = s.apptRepo.GetByIDForUpdate(ctx, tx, id)
		if err != nil {
			return err
		}

		allowed := false
		for _, next := range validAppointmentTransitions[appt.Status] {
			if next == req.Status {
				allowed = true
				break
			}
		}
		if !allowed {
			return helper.ErrConflict("INVALID_STATUS_TRANSITION", fmt.Sprintf("Transisi status dari %s ke %s tidak diizinkan", appt.Status, req.Status))
		}

		if err := s.apptRepo.UpdateStatus(ctx, tx, id, req.Status); err != nil {
			return err
		}
		appt.Status = req.Status
		return nil
	})

	if err != nil {
		var appErr *helper.AppError
		if errors.As(err, &appErr) {
			return appErr
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return helper.ErrNotFound("Reservasi tidak ditemukan")
		}
		return helper.ErrInternal(err)
	}

	return helper.Success(c, fiber.StatusOK, "Status reservasi berhasil diperbarui", appt)
}

func (s *AppointmentService) GetDoctorQueue(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.ErrUnauthorized("UNAUTHORIZED", "Sesi autentikasi diperlukan")
	}

	date := c.Query("date")
	if date == "" {
		date = time.Now().In(jakartaLocation()).Format("2006-01-02")
	} else if parsed, err := time.Parse("2006-01-02", date); err != nil || parsed.Format("2006-01-02") != date {
		return helper.ErrBadRequest("BAD_REQUEST", "Parameter date harus berformat YYYY-MM-DD")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	doc, err := s.clinicRepo.GetDoctorByUserID(ctx, nil, user.UserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return helper.ErrForbidden("Profil dokter tidak ditemukan untuk akun ini")
		}
		return helper.ErrInternal(err)
	}

	queue, err := s.apptRepo.ListDoctorQueue(ctx, nil, doc.ID, date)
	if err != nil {
		return helper.ErrInternal(err)
	}

	return helper.Success(c, fiber.StatusOK, "Antrean dokter berhasil diambil", queue)
}

func isValidAppointmentStatus(status model.AppointmentStatus) bool {
	switch status {
	case model.StatusBooked, model.StatusArrived, model.StatusInConsultation,
		model.StatusCompleted, model.StatusCancelled, model.StatusNoShow:
		return true
	default:
		return false
	}
}

func parseOptionalQueryID(c *fiber.Ctx, name string) (*int64, error) {
	val := c.Query(name)
	if val == "" {
		return nil, nil
	}
	id, err := strconv.ParseInt(val, 10, 64)
	if err != nil || id <= 0 {
		return nil, helper.ErrBadRequest("BAD_REQUEST", name+" harus berupa ID positif")
	}
	return &id, nil
}

func parsePagination(c *fiber.Ctx) (int, int) {
	page := 1
	limit := 20
	if p, err := strconv.Atoi(c.Query("page")); err == nil && p > 0 {
		page = p
	}
	if l, err := strconv.Atoi(c.Query("limit")); err == nil && l > 0 {
		if l > 100 {
			l = 100
		}
		limit = l
	}
	return page, limit
}
