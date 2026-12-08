package route

import (
	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jamaalul/proyek1pbl/app/service"
	"github.com/jamaalul/proyek1pbl/helper"
	"github.com/redis/go-redis/v9"
)

type Dependencies struct {
	Pool               *pgxpool.Pool
	Redis              *redis.Client
	JWT                *helper.JWTManager
	Permissions        *helper.PermissionSet
	Denylist           *helper.TokenDenylist
	AuthService        *service.AuthService
	ClinicService      *service.ClinicService
	AppointmentService *service.AppointmentService
	MedicalService     *service.MedicalRecordService
}

func Register(app *fiber.App, deps Dependencies) {
	app.Get("/", func(c *fiber.Ctx) error {
		return helper.Success(c, fiber.StatusOK, "Boilerplate berjalan", fiber.Map{
			"version": "1.0.0",
			"health":  "/health",
		})
	})

	app.Get("/health", func(c *fiber.Ctx) error {
		dbStatus := "ok"
		if deps.Pool == nil {
			dbStatus = "fallback (offline)"
		} else {
			if err := deps.Pool.Ping(c.Context()); err != nil {
				dbStatus = "error: " + err.Error()
			}
		}

		redisStatus := "ok"
		if deps.Redis == nil {
			redisStatus = "fallback (offline)"
		} else {
			if err := deps.Redis.Ping(c.Context()).Err(); err != nil {
				redisStatus = "error: " + err.Error()
			}
		}

		return helper.Success(c, fiber.StatusOK, "server dan basis data berjalan normal", fiber.Map{
			"postgres": dbStatus,
			"redis":    redisStatus,
		})
	})

	v1 := app.Group("/api/v1")
	if deps.AuthService != nil {
		RegisterAuthRoutes(v1, deps.AuthService, deps.JWT, deps.Denylist)
	}
	if deps.ClinicService != nil {
		RegisterClinicRoutes(v1, deps.ClinicService, deps.JWT, deps.Permissions, deps.Denylist)
	}
	if deps.AppointmentService != nil {
		RegisterAppointmentRoutes(v1, deps.AppointmentService, deps.JWT, deps.Permissions, deps.Denylist)
	}
	if deps.MedicalService != nil {
		RegisterMedicalRoutes(v1, deps.MedicalService, deps.JWT, deps.Permissions, deps.Denylist)
	}
}
