package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/hibiken/asynq"
	"github.com/jamaalul/proyek1pbl/app/model"
)

func TestWorkerMux_NilMailerConcurrent(t *testing.T) {
	mux := NewWorkerMux(nil)
	task := asynq.NewTask(model.TaskTypeAppointmentConfirmation, []byte(`{}`))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := mux.ProcessTask(context.Background(), task); err != nil {
				t.Error(err)
			}
		}()
	}
	close(start)
	wg.Wait()
}

type mockMailer struct {
	sentTo   string
	sentSub  string
	sentBody string
	err      error
}

func (m *mockMailer) Send(ctx context.Context, to, subject, body string) error {
	m.sentTo = to
	m.sentSub = subject
	m.sentBody = body
	return m.err
}

func TestWorkerMux_AppointmentConfirmation(t *testing.T) {
	mock := &mockMailer{}
	mux := NewWorkerMux(mock)

	payload := model.AppointmentConfirmationPayload{
		AppointmentID: 202,
		PatientEmail:  "patient@test.com",
		PatientName:   "Ahmad",
		QueueNumber:   3,
		PracticeDate:  "2026-12-05",
	}

	task, err := model.NewAppointmentConfirmationTask(payload)
	if err != nil {
		t.Fatalf("failed to create task: %v", err)
	}

	err = mux.ProcessTask(context.Background(), task)
	if err != nil {
		t.Fatalf("expected nil error processing task, got: %v", err)
	}

	if mock.sentTo != "patient@test.com" {
		t.Errorf("sentTo = %s, want patient@test.com", mock.sentTo)
	}
	if mock.sentSub != "Konfirmasi Reservasi Antrean #3" || mock.sentBody != "Halo Ahmad, reservasi Anda pada tanggal 2026-12-05 berhasil dengan nomor antrean 3." {
		t.Fatal("subject/body mismatch")
	}
	var decoded model.AppointmentConfirmationPayload
	if err := json.Unmarshal(task.Payload(), &decoded); err != nil || decoded != payload || task.Type() != model.TaskTypeAppointmentConfirmation {
		t.Fatal("task payload/type mismatch")
	}
}

func TestWorkerMux_Errors(t *testing.T) {
	for _, data := range []string{"{", `{"queue_number":"bad"}`} {
		mock := &mockMailer{}
		err := NewWorkerMux(mock).ProcessTask(context.Background(), asynq.NewTask(model.TaskTypeAppointmentConfirmation, []byte(data)))
		if err == nil || mock.sentTo != "" {
			t.Fatal("invalid JSON/type must fail before mailer")
		}
	}
	want := errors.New("mailer unavailable")
	mock := &mockMailer{err: want}
	task, err := model.NewAppointmentConfirmationTask(model.AppointmentConfirmationPayload{AppointmentID: 1, PatientEmail: "test@example.test", PatientName: "Test", QueueNumber: 1, PracticeDate: "2099-01-02"})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewWorkerMux(mock).ProcessTask(context.Background(), task); !errors.Is(err, want) || errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("mailer error must remain retryable: %v", err)
	}
	if err := NewWorkerMux(nil).ProcessTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	// Existing payload contract has no required-field validation; do not invent it here.
	if err := NewWorkerMux(&mockMailer{}).ProcessTask(context.Background(), asynq.NewTask(model.TaskTypeAppointmentConfirmation, []byte(`{}`))); err != nil {
		t.Fatalf("existing empty-object behavior changed: %v", err)
	}
}
