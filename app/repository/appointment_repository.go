package repository

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jamaalul/proyek1pbl/app/model"
)

type AppointmentRepository interface {
	Create(ctx context.Context, db DBTX, appt *model.Appointment) error
	GetByID(ctx context.Context, db DBTX, id int64) (*model.Appointment, error)
	GetByIDForUpdate(ctx context.Context, db DBTX, id int64) (*model.Appointment, error)
	GetNextQueueNumber(ctx context.Context, db DBTX, scheduleID int64) (int, error)
	ListByPatient(ctx context.Context, db DBTX, patientID int64, status *string) ([]model.Appointment, error)
	ListAll(ctx context.Context, db DBTX, scheduleID, doctorID *int64, date, status *string, page, limit int) ([]model.Appointment, int, error)
	ListDoctorQueue(ctx context.Context, db DBTX, doctorID int64, date string) ([]model.Appointment, error)
	UpdateStatus(ctx context.Context, db DBTX, id int64, status model.AppointmentStatus) error
}

type appointmentPostgresRepository struct {
	pool *pgxpool.Pool
}

func NewAppointmentRepository(pool *pgxpool.Pool) AppointmentRepository {
	return &appointmentPostgresRepository{pool: pool}
}

func (r *appointmentPostgresRepository) executor(db DBTX) (DBTX, error) {
	if db != nil {
		return db, nil
	}
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}
	return r.pool, nil
}

func (r *appointmentPostgresRepository) Create(ctx context.Context, db DBTX, appt *model.Appointment) error {
	exec, err := r.executor(db)
	if err != nil {
		return err
	}

	return exec.QueryRow(ctx,
		`INSERT INTO appointments (patient_id, schedule_id, queue_number, status, created_at, updated_at)
		 VALUES ($1, $2, $3, $4, now(), now())
		 RETURNING id, created_at, updated_at`,
		appt.PatientID, appt.ScheduleID, appt.QueueNumber, string(appt.Status),
	).Scan(&appt.ID, &appt.CreatedAt, &appt.UpdatedAt)
}

func (r *appointmentPostgresRepository) GetByID(ctx context.Context, db DBTX, id int64) (*model.Appointment, error) {
	exec, err := r.executor(db)
	if err != nil {
		return nil, err
	}

	var a model.Appointment
	var status string
	var sched model.DoctorSchedule

	err = exec.QueryRow(ctx,
		`SELECT a.id, a.patient_id, u.full_name, a.schedule_id, a.queue_number, a.status, a.created_at, a.updated_at,
		        s.id, s.doctor_id, du.full_name, to_char(s.practice_date, 'YYYY-MM-DD'),
		        to_char(s.start_time, 'HH24:MI'), to_char(s.end_time, 'HH24:MI'), s.quota
		 FROM appointments a
		 JOIN users u ON u.id = a.patient_id
		 JOIN doctor_schedules s ON s.id = a.schedule_id
		 JOIN doctors d ON d.id = s.doctor_id
		 JOIN users du ON du.id = d.user_id
		 WHERE a.id = $1`,
		id,
	).Scan(
		&a.ID, &a.PatientID, &a.PatientName, &a.ScheduleID, &a.QueueNumber, &status, &a.CreatedAt, &a.UpdatedAt,
		&sched.ID, &sched.DoctorID, &sched.DoctorName, &sched.PracticeDate, &sched.StartTime, &sched.EndTime, &sched.Quota,
	)
	if err != nil {
		return nil, err
	}
	a.Status = model.AppointmentStatus(status)
	a.Schedule = &sched
	return &a, nil
}

func (r *appointmentPostgresRepository) GetByIDForUpdate(ctx context.Context, db DBTX, id int64) (*model.Appointment, error) {
	exec, err := r.executor(db)
	if err != nil {
		return nil, err
	}

	var a model.Appointment
	var status string
	var sched model.DoctorSchedule

	err = exec.QueryRow(ctx,
		`SELECT a.id, a.patient_id, a.schedule_id, a.queue_number, a.status, a.created_at, a.updated_at,
		        s.id, s.doctor_id, to_char(s.practice_date, 'YYYY-MM-DD'),
		        to_char(s.start_time, 'HH24:MI'), to_char(s.end_time, 'HH24:MI'), s.quota
		 FROM appointments a
		 JOIN doctor_schedules s ON s.id = a.schedule_id
		 WHERE a.id = $1
		 FOR UPDATE OF a`,
		id,
	).Scan(
		&a.ID, &a.PatientID, &a.ScheduleID, &a.QueueNumber, &status, &a.CreatedAt, &a.UpdatedAt,
		&sched.ID, &sched.DoctorID, &sched.PracticeDate, &sched.StartTime, &sched.EndTime, &sched.Quota,
	)
	if err != nil {
		return nil, err
	}
	a.Status = model.AppointmentStatus(status)
	a.Schedule = &sched
	return &a, nil
}

func (r *appointmentPostgresRepository) GetNextQueueNumber(ctx context.Context, db DBTX, scheduleID int64) (int, error) {
	exec, err := r.executor(db)
	if err != nil {
		return 0, err
	}

	var next int
	err = exec.QueryRow(ctx,
		`SELECT COALESCE(MAX(queue_number), 0) + 1 FROM appointments WHERE schedule_id = $1`,
		scheduleID,
	).Scan(&next)
	return next, err
}

func (r *appointmentPostgresRepository) ListByPatient(ctx context.Context, db DBTX, patientID int64, status *string) ([]model.Appointment, error) {
	exec, err := r.executor(db)
	if err != nil {
		return nil, err
	}

	query := `
		SELECT a.id, a.patient_id, a.schedule_id, a.queue_number, a.status, a.created_at, a.updated_at,
		       s.id, s.doctor_id, du.full_name, to_char(s.practice_date, 'YYYY-MM-DD'),
		       to_char(s.start_time, 'HH24:MI'), to_char(s.end_time, 'HH24:MI'), s.quota
		FROM appointments a
		JOIN doctor_schedules s ON s.id = a.schedule_id
		JOIN doctors d ON d.id = s.doctor_id
		JOIN users du ON du.id = d.user_id
		WHERE a.patient_id = $1
	`
	args := []any{patientID}
	if status != nil && *status != "" {
		query += " AND a.status = $2"
		args = append(args, *status)
	}
	query += " ORDER BY a.created_at DESC, a.id DESC"

	rows, err := exec.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list patient appointments: %w", err)
	}
	defer rows.Close()

	result := []model.Appointment{}
	for rows.Next() {
		var a model.Appointment
		var st string
		var sched model.DoctorSchedule
		if err := rows.Scan(
			&a.ID, &a.PatientID, &a.ScheduleID, &a.QueueNumber, &st, &a.CreatedAt, &a.UpdatedAt,
			&sched.ID, &sched.DoctorID, &sched.DoctorName, &sched.PracticeDate, &sched.StartTime, &sched.EndTime, &sched.Quota,
		); err != nil {
			return nil, fmt.Errorf("scan appointment: %w", err)
		}
		a.Status = model.AppointmentStatus(st)
		a.Schedule = &sched
		result = append(result, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list patient appointments: %w", err)
	}
	return result, nil
}

func (r *appointmentPostgresRepository) ListAll(ctx context.Context, db DBTX, scheduleID, doctorID *int64, date, status *string, page, limit int) ([]model.Appointment, int, error) {
	exec, err := r.executor(db)
	if err != nil {
		return nil, 0, err
	}

	var conditions []string
	var args []any
	argIdx := 1

	if scheduleID != nil {
		conditions = append(conditions, "a.schedule_id = $"+strconv.Itoa(argIdx))
		args = append(args, *scheduleID)
		argIdx++
	}
	if doctorID != nil {
		conditions = append(conditions, "s.doctor_id = $"+strconv.Itoa(argIdx))
		args = append(args, *doctorID)
		argIdx++
	}
	if date != nil && *date != "" {
		conditions = append(conditions, "s.practice_date = $"+strconv.Itoa(argIdx)+"::date")
		args = append(args, *date)
		argIdx++
	}
	if status != nil && *status != "" {
		conditions = append(conditions, "a.status = $"+strconv.Itoa(argIdx))
		args = append(args, *status)
		argIdx++
	}

	whereClause := ""
	if len(conditions) > 0 {
		whereClause = " WHERE " + strings.Join(conditions, " AND ")
	}

	countQuery := `
		SELECT COUNT(*)
		FROM appointments a
		JOIN doctor_schedules s ON s.id = a.schedule_id
	` + whereClause

	var total int
	if err := exec.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count appointments: %w", err)
	}

	offset := (page - 1) * limit
	dataQuery := `
		SELECT a.id, a.patient_id, u.full_name, a.schedule_id, a.queue_number, a.status, a.created_at, a.updated_at,
		       s.id, s.doctor_id, du.full_name, to_char(s.practice_date, 'YYYY-MM-DD'),
		       to_char(s.start_time, 'HH24:MI'), to_char(s.end_time, 'HH24:MI'), s.quota
		FROM appointments a
		JOIN users u ON u.id = a.patient_id
		JOIN doctor_schedules s ON s.id = a.schedule_id
		JOIN doctors d ON d.id = s.doctor_id
		JOIN users du ON du.id = d.user_id
	` + whereClause + `
		ORDER BY s.practice_date ASC, a.schedule_id ASC, a.queue_number ASC
		LIMIT $` + strconv.Itoa(argIdx) + ` OFFSET $` + strconv.Itoa(argIdx+1)

	dataArgs := append(args, limit, offset)
	rows, err := exec.Query(ctx, dataQuery, dataArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list all appointments: %w", err)
	}
	defer rows.Close()

	result := []model.Appointment{}
	for rows.Next() {
		var a model.Appointment
		var st string
		var sched model.DoctorSchedule
		if err := rows.Scan(
			&a.ID, &a.PatientID, &a.PatientName, &a.ScheduleID, &a.QueueNumber, &st, &a.CreatedAt, &a.UpdatedAt,
			&sched.ID, &sched.DoctorID, &sched.DoctorName, &sched.PracticeDate, &sched.StartTime, &sched.EndTime, &sched.Quota,
		); err != nil {
			return nil, 0, fmt.Errorf("scan appointment: %w", err)
		}
		a.Status = model.AppointmentStatus(st)
		a.Schedule = &sched
		result = append(result, a)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("list all appointments: %w", err)
	}
	return result, total, nil
}

func (r *appointmentPostgresRepository) ListDoctorQueue(ctx context.Context, db DBTX, doctorID int64, date string) ([]model.Appointment, error) {
	exec, err := r.executor(db)
	if err != nil {
		return nil, err
	}

	rows, err := exec.Query(ctx,
		`SELECT a.id, a.patient_id, u.full_name, a.schedule_id, a.queue_number, a.status, a.created_at, a.updated_at,
		        s.id, s.doctor_id, to_char(s.practice_date, 'YYYY-MM-DD'),
		        to_char(s.start_time, 'HH24:MI'), to_char(s.end_time, 'HH24:MI'), s.quota
		 FROM appointments a
		 JOIN users u ON u.id = a.patient_id
		 JOIN doctor_schedules s ON s.id = a.schedule_id
		 WHERE s.doctor_id = $1 AND s.practice_date = $2::date
		 ORDER BY s.start_time ASC, a.queue_number ASC`,
		doctorID, date,
	)
	if err != nil {
		return nil, fmt.Errorf("list doctor queue: %w", err)
	}
	defer rows.Close()

	result := []model.Appointment{}
	for rows.Next() {
		var a model.Appointment
		var st string
		var sched model.DoctorSchedule
		if err := rows.Scan(
			&a.ID, &a.PatientID, &a.PatientName, &a.ScheduleID, &a.QueueNumber, &st, &a.CreatedAt, &a.UpdatedAt,
			&sched.ID, &sched.DoctorID, &sched.PracticeDate, &sched.StartTime, &sched.EndTime, &sched.Quota,
		); err != nil {
			return nil, fmt.Errorf("scan queue item: %w", err)
		}
		a.Status = model.AppointmentStatus(st)
		a.Schedule = &sched
		result = append(result, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list doctor queue: %w", err)
	}
	return result, nil
}

func (r *appointmentPostgresRepository) UpdateStatus(ctx context.Context, db DBTX, id int64, status model.AppointmentStatus) error {
	exec, err := r.executor(db)
	if err != nil {
		return err
	}

	_, err = exec.Exec(ctx,
		`UPDATE appointments SET status = $1, updated_at = now() WHERE id = $2`,
		string(status), id,
	)
	return err
}
