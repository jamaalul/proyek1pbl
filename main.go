package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jamaalul/proyek1pbl/app/repository"
	"github.com/jamaalul/proyek1pbl/app/service"
	"github.com/jamaalul/proyek1pbl/config"
	"github.com/jamaalul/proyek1pbl/database"
	"github.com/jamaalul/proyek1pbl/helper"
	"github.com/jamaalul/proyek1pbl/route"
	"github.com/redis/go-redis/v9"
)

func main() {
	if err := run(); err != nil {
		log.Printf("[ERROR] %v", err)
		os.Exit(1)
	}
}

func run() error {
	roleFlag := flag.String("role", "api", "Tipe instance: 'api' atau 'worker'")
	flag.Parse()

	if *roleFlag == "worker" {
		return runWorker()
	}

	// 1. Muat environment & validasi konfigurasi startup (PRD §11)
	config.LoadEnv()

	appEnv := config.GetEnv("APP_ENV", "development")
	tz := config.GetEnv("APP_TIMEZONE", "Asia/Jakarta")
	if _, err := time.LoadLocation(tz); err != nil {
		return fmt.Errorf("APP_TIMEZONE tidak valid (%s): %w", tz, err)
	}

	jwtSecret := config.GetEnv("JWT_SECRET", "")
	if appEnv != "development" && len(jwtSecret) < 32 {
		return fmt.Errorf("JWT_SECRET minimal 32 karakter di luar mode development")
	}
	if jwtSecret == "" {
		jwtSecret = "supersecretjwtkey_min32characters_2026"
	}

	// 2. Hubungkan ke database PostgreSQL
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.NewPool(ctx)
	if err != nil {
		log.Printf("[PERINGATAN] PostgreSQL tidak dapat dihubungi (%v). Berjalan dalam mode fallback.\n", err)
		pool = nil
	} else {
		defer pool.Close()
		log.Println("[INFO] Terhubung ke basis data PostgreSQL")
	}

	// 3. Setup JWT Manager & Autorisasi RBAC
	jwtIssuer := config.GetEnv("JWT_ISSUER", "4-sehat-5-haji")
	accessTTL := time.Duration(config.GetEnvInt("JWT_TTL_MINUTES", 60)) * time.Minute
	jwtManager := helper.NewJWTManager(jwtSecret, jwtIssuer, accessTTL)

	permissions := helper.NewPermissionSet(helper.DefaultClinicPermissions())

	// 4. Inisialisasi Fiber App dengan Centralized Error Handler & Global Middlewares
	app := config.NewApp()

	txMgr := repository.NewTxManager(pool)
	userRepo := repository.NewUserRepository(pool)
	if err := database.SeedAdmin(ctx, pool, userRepo); err != nil {
		log.Printf("[PERINGATAN] Gagal seed admin awal: %v\n", err)
	}

	redisOpt := config.RedisOpt()
	redisClient := redis.NewClient(&redis.Options{
		Addr:     redisOpt.Addr,
		Password: redisOpt.Password,
		DB:       redisOpt.DB,
	})
	defer redisClient.Close()

	denylist := helper.NewTokenDenylist(redisClient)
	authService := service.NewAuthService(userRepo, jwtManager, denylist)

	clinicRepo := repository.NewClinicRepository(pool)
	clinicService := service.NewClinicService(clinicRepo, txMgr)

	asynqClient := asynq.NewClient(redisOpt)
	defer asynqClient.Close()

	apptRepo := repository.NewAppointmentRepository(pool)
	apptService := service.NewAppointmentService(apptRepo, clinicRepo, userRepo, txMgr, asynqClient)

	recordRepo := repository.NewMedicalRecordRepository(pool)
	medicalService := service.NewMedicalRecordService(recordRepo, apptRepo, clinicRepo, txMgr)

	// 5. Daftarkan Endpoint Router
	route.Register(app, route.Dependencies{
		Pool:               pool,
		Redis:              redisClient,
		JWT:                jwtManager,
		Permissions:        permissions,
		Denylist:           denylist,
		AuthService:        authService,
		ClinicService:      clinicService,
		AppointmentService: apptService,
		MedicalService:     medicalService,
	})

	// Start menjalankan goroutine internal tanpa signal handler kedua dari Run.
	workerServer := config.NewWorkerServer(nil)
	if err := workerServer.Start(NewWorkerMux(helper.NewLogMailer(nil))); err != nil {
		return fmt.Errorf("memulai Asynq worker: %w", err)
	}
	defer workerServer.Shutdown()
	if err := workerServer.Ping(); err != nil {
		return fmt.Errorf("koneksi Redis worker gagal: %w", err)
	}
	log.Println("[INFO] Asynq worker server berjalan di background...")

	// 6. Jalankan Server HTTP
	port := config.GetEnv("APP_PORT", "3000")
	go func() {
		addr := fmt.Sprintf(":%s", port)
		log.Printf("[INFO] Server HTTP berjalan di http://localhost%s\n", addr)
		if err := app.Listen(addr); err != nil {
			log.Printf("[INFO] Server berhenti: %v\n", err)
		}
	}()

	// 8. Graceful Shutdown
	<-ctx.Done()
	log.Println("[INFO] Menerima sinyal terminasi, mematikan server dan worker secara graceful...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := app.ShutdownWithContext(shutdownCtx); err != nil {
		log.Printf("[ERROR] Gagal mematikan server Fiber secara normal: %v\n", err)
	}

	return nil
}
