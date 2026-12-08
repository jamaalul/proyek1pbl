package model

import "time"

type AppointmentStatus string

const (
	StatusBooked         AppointmentStatus = "booked"
	StatusArrived        AppointmentStatus = "arrived"
	StatusInConsultation AppointmentStatus = "in_consultation"
	StatusCompleted      AppointmentStatus = "completed"
	StatusCancelled      AppointmentStatus = "cancelled"
	StatusNoShow         AppointmentStatus = "no_show"
)

type Appointment struct {
	ID          int64             `json:"id"`
	PatientID   int64             `json:"patient_id"`
	PatientName string            `json:"patient_name,omitempty"`
	ScheduleID  int64             `json:"schedule_id"`
	Schedule    *DoctorSchedule   `json:"schedule,omitempty"`
	QueueNumber int               `json:"queue_number"`
	Status      AppointmentStatus `json:"status"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
}

type CreateAppointmentRequest struct {
	ScheduleID int64 `json:"schedule_id" validate:"required,gt=0"`
}

type UpdateAppointmentStatusRequest struct {
	Status AppointmentStatus `json:"status" validate:"required"`
}
