package model

import "time"

type MedicalRecord struct {
	ID            int64          `json:"id"`
	AppointmentID int64          `json:"appointment_id"`
	DoctorID      int64          `json:"doctor_id"`
	DoctorName    string         `json:"doctor_name,omitempty"`
	PatientID     int64          `json:"patient_id,omitempty"`
	PatientName   string         `json:"patient_name,omitempty"`
	Complaint     string         `json:"complaint,omitempty"`
	Diagnosis     string         `json:"diagnosis"`
	Notes         string         `json:"notes,omitempty"`
	Prescriptions []Prescription `json:"prescriptions"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

type Prescription struct {
	ID              int64     `json:"id"`
	MedicalRecordID int64     `json:"medical_record_id"`
	MedicationName  string    `json:"medication_name"`
	Dosage          string    `json:"dosage,omitempty"`
	Instructions    string    `json:"instructions,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
}

type CreateMedicalRecordRequest struct {
	AppointmentID int64                       `json:"appointment_id" validate:"required,gt=0"`
	Complaint     string                      `json:"complaint,omitempty"`
	Diagnosis     string                      `json:"diagnosis" validate:"required"`
	Notes         string                      `json:"notes,omitempty"`
	Prescriptions []CreatePrescriptionSubItem `json:"prescriptions,omitempty" validate:"dive"`
}

type CreatePrescriptionSubItem struct {
	MedicationName string `json:"medication_name" validate:"required"`
	Dosage         string `json:"dosage,omitempty"`
	Instructions   string `json:"instructions,omitempty"`
}
