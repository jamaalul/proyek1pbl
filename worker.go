package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/hibiken/asynq"
	"github.com/jamaalul/proyek1pbl/app/model"
	"github.com/jamaalul/proyek1pbl/config"
	"github.com/jamaalul/proyek1pbl/helper"
)

// NewWorkerMux mengonfigurasi multiplexer routing task untuk background worker Asynq.
func NewWorkerMux(mailer helper.Mailer) *asynq.ServeMux {
	if mailer == nil {
		mailer = helper.NewLogMailer(nil)
	}
	mux := asynq.NewServeMux()

	mux.HandleFunc(model.TaskTypeAppointmentConfirmation, func(ctx context.Context, t *asynq.Task) error {
		var payload model.AppointmentConfirmationPayload
		if err := json.Unmarshal(t.Payload(), &payload); err != nil {
			return fmt.Errorf("json unmarshal payload: %w", err)
		}

		subject := fmt.Sprintf("Konfirmasi Reservasi Antrean #%d", payload.QueueNumber)
		body := fmt.Sprintf("Halo %s, reservasi Anda pada tanggal %s berhasil dengan nomor antrean %d.",
			payload.PatientName, payload.PracticeDate, payload.QueueNumber)

		return mailer.Send(ctx, payload.PatientEmail, subject, body)
	})

	return mux
}

func runWorker() error {
	config.LoadEnv()

	srv := config.NewWorkerServer(nil)
	mailer := helper.NewLogMailer(nil)
	mux := NewWorkerMux(mailer)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := srv.Start(mux); err != nil {
		return fmt.Errorf("memulai Asynq worker: %w", err)
	}
	defer srv.Shutdown()
	if err := srv.Ping(); err != nil {
		return fmt.Errorf("koneksi Redis worker gagal: %w", err)
	}
	log.Println("[INFO] Background worker Asynq berjalan...")

	<-ctx.Done()
	log.Println("[INFO] Menghentikan background worker secara graceful...")
	return nil
}
