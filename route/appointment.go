package route

import (
	"github.com/gofiber/fiber/v2"
	"github.com/jamaalul/proyek1pbl/app/service"
	"github.com/jamaalul/proyek1pbl/helper"
	"github.com/jamaalul/proyek1pbl/middleware"
)

func RegisterAppointmentRoutes(r fiber.Router, svc *service.AppointmentService, jwtMgr *helper.JWTManager, perms *helper.PermissionSet, denylist ...*helper.TokenDenylist) {
	api := r.Group("", middleware.RequireAuth(jwtMgr, denylist...))

	// Pasien
	api.Post("/appointments", middleware.RequirePermission(perms, "appointment:create"), svc.Create)
	api.Get("/appointments/me", middleware.RequirePermission(perms, "appointment:read_self"), svc.ListMy)
	api.Patch("/appointments/:id/cancel", middleware.RequirePermission(perms, "appointment:cancel_self"), svc.Cancel)

	// Admin
	api.Get("/appointments", middleware.RequirePermission(perms, "appointment:read_all"), svc.ListAll)
	api.Patch("/appointments/:id/status", middleware.RequirePermission(perms, "appointment:update_status"), svc.UpdateStatus)

	// Doctor Queue
	api.Get("/doctor/queue", middleware.RequirePermission(perms, "queue:read_doctor"), svc.GetDoctorQueue)
}
