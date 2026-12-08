package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jamaalul/proyek1pbl/app/model"
)

type MedicalRecordRepository interface {
	Create(ctx context.Context, db DBTX, record *model.MedicalRecord) error
	GetByID(ctx context.Context, db DBTX, id int64) (*model.MedicalRecord, error)
	GetByAppointmentID(ctx context.Context, db DBTX, appointmentID int64) (*model.MedicalRecord, error)
	ListByPatient(ctx context.Context, db DBTX, patientID int64, page, limit int) ([]model.MedicalRecord, int, error)
	CreatePrescription(ctx context.Context, db DBTX, p *model.Prescription) error
	ListPrescriptionsByRecordID(ctx context.Context, db DBTX, recordID int64) ([]model.Prescription, error)
}

type medicalRecordPostgresRepository struct {
	pool *pgxpool.Pool
}

func NewMedicalRecordRepository(pool *pgxpool.Pool) MedicalRecordRepository {
	return &medicalRecordPostgresRepository{pool: pool}
}

func (r *medicalRecordPostgresRepository) executor(db DBTX) (DBTX, error) {
	if db != nil {
		return db, nil
	}
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}
	return r.pool, nil
}

func (r *medicalRecordPostgresRepository) Create(ctx context.Context, db DBTX, record *model.MedicalRecord) error {
	exec, err := r.executor(db)
	if err != nil {
		return err
	}

	return exec.QueryRow(ctx,
		`INSERT INTO medical_records (appointment_id, doctor_id, complaint, diagnosis, notes, created_at, updated_at)
		 VALUES ($1, $2, $3, $4, $5, now(), now())
		 RETURNING id, created_at, updated_at`,
		record.AppointmentID, record.DoctorID, record.Complaint, record.Diagnosis, record.Notes,
	).Scan(&record.ID, &record.CreatedAt, &record.UpdatedAt)
}

func (r *medicalRecordPostgresRepository) GetByID(ctx context.Context, db DBTX, id int64) (*model.MedicalRecord, error) {
	exec, err := r.executor(db)
	if err != nil {
		return nil, err
	}

	var mr model.MedicalRecord
	err = exec.QueryRow(ctx,
		`SELECT mr.id, mr.appointment_id, mr.doctor_id, du.full_name, a.patient_id, pu.full_name,
		        COALESCE(mr.complaint, ''), mr.diagnosis, COALESCE(mr.notes, ''), mr.created_at, mr.updated_at
		 FROM medical_records mr
		 JOIN appointments a ON a.id = mr.appointment_id
		 JOIN users pu ON pu.id = a.patient_id
		 JOIN doctors d ON d.id = mr.doctor_id
		 JOIN users du ON du.id = d.user_id
		 WHERE mr.id = $1`,
		id,
	).Scan(
		&mr.ID, &mr.AppointmentID, &mr.DoctorID, &mr.DoctorName, &mr.PatientID, &mr.PatientName,
		&mr.Complaint, &mr.Diagnosis, &mr.Notes, &mr.CreatedAt, &mr.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	prescriptions, err := r.ListPrescriptionsByRecordID(ctx, exec, mr.ID)
	if err != nil {
		return nil, err
	}
	mr.Prescriptions = prescriptions
	return &mr, nil
}

func (r *medicalRecordPostgresRepository) GetByAppointmentID(ctx context.Context, db DBTX, appointmentID int64) (*model.MedicalRecord, error) {
	exec, err := r.executor(db)
	if err != nil {
		return nil, err
	}

	var mr model.MedicalRecord
	err = exec.QueryRow(ctx,
		`SELECT id, appointment_id, doctor_id, COALESCE(complaint, ''), diagnosis, COALESCE(notes, ''), created_at, updated_at
		 FROM medical_records
		 WHERE appointment_id = $1`,
		appointmentID,
	).Scan(&mr.ID, &mr.AppointmentID, &mr.DoctorID, &mr.Complaint, &mr.Diagnosis, &mr.Notes, &mr.CreatedAt, &mr.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &mr, nil
}

func (r *medicalRecordPostgresRepository) ListByPatient(ctx context.Context, db DBTX, patientID int64, page, limit int) ([]model.MedicalRecord, int, error) {
	exec, err := r.executor(db)
	if err != nil {
		return nil, 0, err
	}

	var total int
	err = exec.QueryRow(ctx,
		`SELECT COUNT(*)
		 FROM medical_records mr
		 JOIN appointments a ON a.id = mr.appointment_id
		 WHERE a.patient_id = $1`,
		patientID,
	).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count patient medical records: %w", err)
	}

	offset := (page - 1) * limit
	rows, err := exec.Query(ctx,
		`SELECT mr.id, mr.appointment_id, mr.doctor_id, du.full_name, a.patient_id,
		        COALESCE(mr.complaint, ''), mr.diagnosis, COALESCE(mr.notes, ''), mr.created_at, mr.updated_at
		 FROM medical_records mr
		 JOIN appointments a ON a.id = mr.appointment_id
		 JOIN doctors d ON d.id = mr.doctor_id
		 JOIN users du ON du.id = d.user_id
		 WHERE a.patient_id = $1
		 ORDER BY mr.created_at DESC, mr.id DESC
		 LIMIT $2 OFFSET $3`,
		patientID, limit, offset,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("list patient medical records: %w", err)
	}
	defer rows.Close()

	result := []model.MedicalRecord{}
	for rows.Next() {
		var mr model.MedicalRecord
		if err := rows.Scan(
			&mr.ID, &mr.AppointmentID, &mr.DoctorID, &mr.DoctorName, &mr.PatientID,
			&mr.Complaint, &mr.Diagnosis, &mr.Notes, &mr.CreatedAt, &mr.UpdatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan medical record: %w", err)
		}
		mr.Prescriptions = []model.Prescription{}
		result = append(result, mr)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("list patient medical records: %w", err)
	}
	return result, total, nil
}

func (r *medicalRecordPostgresRepository) CreatePrescription(ctx context.Context, db DBTX, p *model.Prescription) error {
	exec, err := r.executor(db)
	if err != nil {
		return err
	}

	return exec.QueryRow(ctx,
		`INSERT INTO prescriptions (medical_record_id, medication_name, dosage, instructions, created_at)
		 VALUES ($1, $2, $3, $4, now())
		 RETURNING id, created_at`,
		p.MedicalRecordID, p.MedicationName, p.Dosage, p.Instructions,
	).Scan(&p.ID, &p.CreatedAt)
}

func (r *medicalRecordPostgresRepository) ListPrescriptionsByRecordID(ctx context.Context, db DBTX, recordID int64) ([]model.Prescription, error) {
	exec, err := r.executor(db)
	if err != nil {
		return nil, err
	}

	rows, err := exec.Query(ctx,
		`SELECT id, medical_record_id, medication_name, COALESCE(dosage, ''), COALESCE(instructions, ''), created_at
		 FROM prescriptions
		 WHERE medical_record_id = $1
		 ORDER BY id ASC`,
		recordID,
	)
	if err != nil {
		return nil, fmt.Errorf("list prescriptions: %w", err)
	}
	defer rows.Close()

	result := []model.Prescription{}
	for rows.Next() {
		var p model.Prescription
		if err := rows.Scan(&p.ID, &p.MedicalRecordID, &p.MedicationName, &p.Dosage, &p.Instructions, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan prescription: %w", err)
		}
		result = append(result, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list prescriptions: %w", err)
	}
	return result, nil
}
