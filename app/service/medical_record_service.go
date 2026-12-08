package service

import (
	"errors"
	"fmt"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jamaalul/proyek1pbl/app/model"
	"github.com/jamaalul/proyek1pbl/app/repository"
	"github.com/jamaalul/proyek1pbl/helper"
)

type MedicalRecordService struct {
	recordRepo repository.MedicalRecordRepository
	apptRepo   repository.AppointmentRepository
	clinicRepo repository.ClinicRepository
	txMgr      *repository.TxManager
}

func NewMedicalRecordService(
	recordRepo repository.MedicalRecordRepository,
	apptRepo repository.AppointmentRepository,
	clinicRepo repository.ClinicRepository,
	txMgr *repository.TxManager,
) *MedicalRecordService {
	return &MedicalRecordService{
		recordRepo: recordRepo,
		apptRepo:   apptRepo,
		clinicRepo: clinicRepo,
		txMgr:      txMgr,
	}
}

func (s *MedicalRecordService) Create(c *fiber.Ctx) error {
	var req model.CreateMedicalRecordRequest
	if err := helper.ParseAndValidate(c, &req); err != nil {
		return err
	}

	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.ErrUnauthorized("UNAUTHORIZED", "Sesi autentikasi diperlukan")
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

	var record *model.MedicalRecord
	err = s.txMgr.WithTx(ctx, func(tx repository.DBTX) error {
		appt, err := s.apptRepo.GetByIDForUpdate(ctx, tx, req.AppointmentID)
		if err != nil {
			return err
		}

		if appt.Schedule == nil || appt.Schedule.DoctorID != doc.ID {
			return helper.ErrForbidden("Anda tidak berhak membuat rekam medis untuk reservasi dokter lain")
		}

		// Cek duplikasi rekam medis sebelum cek status agar appointment yang sudah completed mengembalikan RECORD_EXISTS
		if _, dupErr := s.recordRepo.GetByAppointmentID(ctx, tx, req.AppointmentID); dupErr == nil {
			return helper.ErrConflict("RECORD_EXISTS", "Rekam medis untuk reservasi ini sudah ada")
		} else if !errors.Is(dupErr, pgx.ErrNoRows) {
			return dupErr
		}

		if appt.Status != model.StatusArrived && appt.Status != model.StatusInConsultation {
			return helper.ErrConflict("INVALID_STATUS_TRANSITION", "Rekam medis hanya dapat dibuat saat status pasien arrived atau in_consultation")
		}

		record = &model.MedicalRecord{
			AppointmentID: req.AppointmentID,
			DoctorID:      doc.ID,
			DoctorName:    doc.FullName,
			PatientID:     appt.PatientID,
			Complaint:     req.Complaint,
			Diagnosis:     req.Diagnosis,
			Notes:         req.Notes,
			Prescriptions: []model.Prescription{},
		}

		if err := s.recordRepo.Create(ctx, tx, record); err != nil {
			return err
		}

		for _, item := range req.Prescriptions {
			p := model.Prescription{
				MedicalRecordID: record.ID,
				MedicationName:  item.MedicationName,
				Dosage:          item.Dosage,
				Instructions:    item.Instructions,
			}
			if err := s.recordRepo.CreatePrescription(ctx, tx, &p); err != nil {
				return err
			}
			record.Prescriptions = append(record.Prescriptions, p)
		}

		return s.apptRepo.UpdateStatus(ctx, tx, appt.ID, model.StatusCompleted)
	})

	if err != nil {
		var appErr *helper.AppError
		if errors.As(err, &appErr) {
			return appErr
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return helper.ErrNotFound("Reservasi tidak ditemukan")
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return helper.ErrConflict("RECORD_EXISTS", "Rekam medis untuk reservasi ini sudah ada")
		}
		return helper.ErrInternal(err)
	}

	location := fmt.Sprintf("/api/v1/medical-records/%d", record.ID)
	return helper.Created(c, "Rekam medis berhasil dibuat", record, location)
}

func (s *MedicalRecordService) ListMyRecords(c *fiber.Ctx) error {
	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.ErrUnauthorized("UNAUTHORIZED", "Sesi autentikasi diperlukan")
	}

	page, limit := parsePagination(c)

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	list, total, err := s.recordRepo.ListByPatient(ctx, nil, user.UserID, page, limit)
	if err != nil {
		return helper.ErrInternal(err)
	}

	return helper.SuccessList(c, "Daftar rekam medis berhasil diambil", list, &model.Meta{
		Page:  page,
		Limit: limit,
		Total: total,
	})
}

func (s *MedicalRecordService) GetByID(c *fiber.Ctx) error {
	id, ok := helper.ParamID64(c)
	if !ok {
		return helper.ErrBadRequest("BAD_REQUEST", "ID rekam medis tidak valid")
	}

	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.ErrUnauthorized("UNAUTHORIZED", "Sesi autentikasi diperlukan")
	}

	if user.Role == string(model.RoleAdmin) {
		return helper.ErrForbidden("Admin tidak memiliki akses ke rekam medis")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	record, err := s.recordRepo.GetByID(ctx, nil, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return helper.ErrNotFound("Rekam medis tidak ditemukan")
		}
		return helper.ErrInternal(err)
	}

	// Scoped visibility (PRD §9.5): return 404 to avoid leaking existence
	switch model.Role(user.Role) {
	case model.RolePasien:
		if record.PatientID != user.UserID {
			return helper.ErrNotFound("Rekam medis tidak ditemukan")
		}
	case model.RoleDokter:
		doc, docErr := s.clinicRepo.GetDoctorByUserID(ctx, nil, user.UserID)
		if docErr != nil || record.DoctorID != doc.ID {
			return helper.ErrNotFound("Rekam medis tidak ditemukan")
		}
	default:
		return helper.ErrForbidden("Akses ditolak")
	}

	return helper.Success(c, fiber.StatusOK, "Rekam medis berhasil diambil", record)
}

func (s *MedicalRecordService) AddPrescription(c *fiber.Ctx) error {
	id, ok := helper.ParamID64(c)
	if !ok {
		return helper.ErrBadRequest("BAD_REQUEST", "ID rekam medis tidak valid")
	}

	var req model.CreatePrescriptionSubItem
	if err := helper.ParseAndValidate(c, &req); err != nil {
		return err
	}

	user, ok := helper.CurrentUser(c)
	if !ok {
		return helper.ErrUnauthorized("UNAUTHORIZED", "Sesi autentikasi diperlukan")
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

	record, err := s.recordRepo.GetByID(ctx, nil, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return helper.ErrNotFound("Rekam medis tidak ditemukan")
		}
		return helper.ErrInternal(err)
	}

	if record.DoctorID != doc.ID {
		return helper.ErrForbidden("Anda tidak berhak menambahkan resep ke rekam medis dokter lain")
	}

	prescription := &model.Prescription{
		MedicalRecordID: id,
		MedicationName:  req.MedicationName,
		Dosage:          req.Dosage,
		Instructions:    req.Instructions,
	}

	if err := s.recordRepo.CreatePrescription(ctx, nil, prescription); err != nil {
		return helper.ErrInternal(err)
	}

	location := fmt.Sprintf("/api/v1/medical-records/%d/prescriptions/%d", id, prescription.ID)
	return helper.Created(c, "Resep berhasil ditambahkan", prescription, location)
}
