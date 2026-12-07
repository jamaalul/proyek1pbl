package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jamaalul/proyek1pbl/app/model"
	"github.com/jamaalul/proyek1pbl/config"
	"github.com/jamaalul/proyek1pbl/internal/testguard"
)

func TestP5AProcess(t *testing.T) {
	role := os.Getenv("P5A_CHILD_ROLE")
	if role == "" {
		return
	}
	if os.Getenv("P5A_CHILD_INTEGRATION") == "1" {
		if err := testguard.Redis(context.Background(), os.Getenv("REDIS_ADDR")); err != nil {
			t.Fatal(err)
		}
	}
	flag.CommandLine = flag.NewFlagSet("p5a", flag.ExitOnError)
	os.Args = []string{"p5a", "-role=" + role}
	main()
}

func TestWorkerStartupFailureExits(t *testing.T) {
	// Own the TCP endpoint for the entire test; never contact another Redis.
	endpoint, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := endpoint.Accept()
			if err != nil {
				return
			}
			conn.Close() // Deliberately fail the Redis handshake.
		}
	}()
	defer func() { endpoint.Close(); wg.Wait() }()
	for _, role := range []string{"worker", "api"} {
		t.Run(role, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestP5AProcess$")
			cmd.Dir = t.TempDir() // Never load repository .env or write application logs there.
			cmd.Env = append(os.Environ(), "P5A_CHILD_ROLE="+role, "P5A_CHILD_INTEGRATION=0", "REDIS_ADDR="+endpoint.Addr().String(), "REDIS_PASSWORD=", "REDIS_DB=15", "DB_HOST=127.0.0.1", "DB_PORT=1", "APP_PORT=0")
			out, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("%s remained alive without a Redis worker", role)
			}
			if err == nil || !bytes.Contains(out, []byte("[ERROR]")) {
				t.Fatalf("startup error not propagated: exit=%v", err)
			}
		})
	}
}

type mailerFunc func(context.Context, string, string, string) error

func (f mailerFunc) Send(ctx context.Context, to, subject, body string) error {
	return f(ctx, to, subject, body)
}

type drainLog struct {
	slog.Handler
	waiting chan struct{}
}

func (h drainLog) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == "Waiting for all workers to finish..." {
		close(h.waiting)
	}
	return h.Handler.Handle(ctx, r)
}

func TestWorker_ProcessModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("child SIGTERM test requires Unix; run Linux test binary in disposable container")
	}
	addr := os.Getenv("P5A_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("disposable Redis required")
	}
	if err := testguard.Redis(context.Background(), addr); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"api", "worker"} {
		t.Run(role, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestP5AProcess$")
			cmd.Dir = t.TempDir()
			cmd.Env = append(os.Environ(), "P5A_CHILD_ROLE="+role, "P5A_CHILD_INTEGRATION=1", "REDIS_ADDR="+addr, "REDIS_PASSWORD=", "REDIS_DB=15", "DB_HOST=127.0.0.1", "DB_PORT=1", "APP_PORT=0")
			reader, writer := io.Pipe()
			cmd.Stdout, cmd.Stderr = writer, writer
			ready := make(chan struct{})
			go func() {
				defer reader.Close()
				buf := make([]byte, 4096)
				text := ""
				announced := false
				for {
					n, err := reader.Read(buf)
					text += string(buf[:n])
					if !announced && strings.Contains(text, "berjalan") && strings.Contains(text, "worker") {
						close(ready)
						announced = true
					}
					if err != nil {
						return
					}
				}
			}()
			defer writer.Close()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					cmd.Process.Kill()
					cmd.Wait()
				}
			}()
			select {
			case <-ready:
			case <-ctx.Done():
				t.Fatal("worker did not start")
			}
			inspector := asynq.NewInspector(asynq.RedisClientOpt{Addr: addr, DB: testguard.RedisDB})
			defer inspector.Close()
			client := asynq.NewClient(asynq.RedisClientOpt{Addr: addr, DB: testguard.RedisDB})
			defer client.Close()
			task, _ := model.NewAppointmentConfirmationTask(model.AppointmentConfirmationPayload{AppointmentID: 1, PatientEmail: "test@example.test", PatientName: "Test", QueueNumber: 1, PracticeDate: "2099-01-02"})
			info, err := client.EnqueueContext(ctx, task, asynq.Retention(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			for {
				state, err := inspector.GetTaskInfo("default", info.ID)
				if err == nil && state.State == asynq.TaskStateCompleted {
					break
				}
				select {
				case <-tick.C:
				case <-ctx.Done():
					t.Fatal("process did not complete task")
				}
			}
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("graceful process exit: %v", err)
			}
			t.Log("process started, completed confirmation task, exited cleanly on SIGTERM")
		})
	}
}

func TestWorker_Redis(t *testing.T) {
	addr := os.Getenv("P5A_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("P5A_TEST_REDIS_ADDR not set; disposable Redis required")
	}
	if err := testguard.Redis(context.Background(), addr); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REDIS_ADDR", addr)
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("REDIS_DB", "15")
	opt := config.RedisOpt()
	client := asynq.NewClient(opt)
	defer client.Close()
	inspector := asynq.NewInspector(opt)
	defer inspector.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	wait := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatal("worker event timed out")
		}
	}
	waitState := func(queue, id string, state asynq.TaskState) {
		t.Helper()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			info, err := inspector.GetTaskInfo(queue, id)
			if err == nil && info.State == state {
				return
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				t.Fatalf("task did not reach %v", state)
			}
		}
	}
	task, err := model.NewAppointmentConfirmationTask(model.AppointmentConfirmationPayload{AppointmentID: 10, PatientEmail: "test@example.test", PatientName: "Test", QueueNumber: 2, PracticeDate: "2099-01-02"})
	if err != nil {
		t.Fatal(err)
	}
	t.Run("configured worker processes and drains active task", func(t *testing.T) {
		entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
		defer close(release)
		waiting := make(chan struct{})
		srv := config.NewWorkerServer(slog.New(drainLog{Handler: slog.NewTextHandler(io.Discard, nil), waiting: waiting}))
		mux := NewWorkerMux(mailerFunc(func(ctx context.Context, to, subject, body string) error {
			defer close(finished)
			if to != "test@example.test" || subject != "Konfirmasi Reservasi Antrean #2" || !strings.Contains(body, "2099-01-02") {
				return fmt.Errorf("payload mismatch")
			}
			close(entered)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}))
		if err := srv.Start(mux); err != nil {
			t.Fatal(err)
		}
		defer srv.Shutdown()
		if err := srv.Ping(); err != nil {
			t.Fatal(err)
		}
		info, err := client.EnqueueContext(ctx, task, asynq.Retention(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if info.Queue != "default" || info.MaxRetry != 25 {
			t.Fatal("unexpected default task configuration")
		}
		wait(entered)
		done := make(chan struct{})
		go func() { srv.Shutdown(); close(done) }()
		wait(waiting)
		// A second Shutdown returns immediately even while the first is draining.
		// This proves why application signal handling must own shutdown exactly once.
		srv.Shutdown()
		select {
		case <-done:
			t.Fatal("shutdown returned with an active blocked task")
		default:
		}
		release <- struct{}{}
		wait(done)
		wait(finished)
		waitState(info.Queue, info.ID, asynq.TaskStateCompleted)
		if err := srv.Start(mux); !errors.Is(err, asynq.ErrServerClosed) {
			t.Fatalf("closed server restart: %v", err)
		}
	})
	t.Run("invalid JSON is archived after configured retry budget", func(t *testing.T) {
		server := config.NewWorkerServer(slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err := server.Start(NewWorkerMux(mailerFunc(func(context.Context, string, string, string) error { return errors.New("invalid JSON reached mailer") }))); err != nil {
			t.Fatal(err)
		}
		defer server.Shutdown()
		info, err := client.EnqueueContext(ctx, asynq.NewTask(model.TaskTypeAppointmentConfirmation, []byte("{")), asynq.MaxRetry(0))
		if err != nil {
			t.Fatal(err)
		}
		waitState(info.Queue, info.ID, asynq.TaskStateArchived)
		info, err = inspector.GetTaskInfo("default", info.ID)
		if err != nil || !strings.Contains(info.LastErr, "json unmarshal payload") {
			t.Fatal("invalid JSON error lost")
		}
	})
	t.Run("mailer failure retries and succeeds", func(t *testing.T) {
		var calls atomic.Int32
		queue := "p6b-retry-" + os.Getenv("P6B_TEST_INSTANCE_TOKEN")
		server := asynq.NewServer(opt, asynq.Config{Concurrency: 1, Queues: map[string]int{queue: 1}, TaskCheckInterval: 10 * time.Millisecond, DelayedTaskCheckInterval: 100 * time.Millisecond, RetryDelayFunc: func(int, error, *asynq.Task) time.Duration { return 0 }})
		if err := server.Start(NewWorkerMux(mailerFunc(func(context.Context, string, string, string) error {
			if calls.Add(1) == 1 {
				return errors.New("temporary mailer failure")
			}
			return nil
		}))); err != nil {
			t.Fatal(err)
		}
		defer server.Shutdown()
		info, err := client.EnqueueContext(ctx, task, asynq.Queue(queue), asynq.MaxRetry(1), asynq.Retention(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		waitState(queue, info.ID, asynq.TaskStateCompleted)
		info, err = inspector.GetTaskInfo(queue, info.ID)
		if err != nil || calls.Load() != 2 || info.Retried != 1 {
			t.Fatalf("retry calls=%d err=%v", calls.Load(), err)
		}
	})
	t.Run("shutdown timeout requeues unfinished task", func(t *testing.T) {
		entered, exited := make(chan struct{}), make(chan struct{})
		queue := "p6b-timeout-" + os.Getenv("P6B_TEST_INSTANCE_TOKEN")
		server := asynq.NewServer(opt, asynq.Config{Concurrency: 1, Queues: map[string]int{queue: 1}, ShutdownTimeout: 100 * time.Millisecond, TaskCheckInterval: 10 * time.Millisecond})
		if err := server.Start(NewWorkerMux(mailerFunc(func(ctx context.Context, _, _, _ string) error {
			close(entered)
			<-ctx.Done()
			close(exited)
			return ctx.Err()
		}))); err != nil {
			t.Fatal(err)
		}
		defer server.Shutdown()
		info, err := client.EnqueueContext(ctx, task, asynq.Queue(queue))
		if err != nil {
			t.Fatal(err)
		}
		wait(entered)
		server.Shutdown()
		wait(exited)
		waitState(queue, info.ID, asynq.TaskStatePending)
		if err := testguard.Redis(ctx, addr); err != nil {
			t.Fatal(err)
		}
		if err := inspector.DeleteTask(queue, info.ID); err != nil {
			t.Fatal(err)
		}
		t.Log("timeout cancelled handler; unfinished task returned to pending, not delivered")
	})
}
