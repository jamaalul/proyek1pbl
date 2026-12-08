package route

import (
	"github.com/gofiber/fiber/v2"
	"github.com/jamaalul/proyek1pbl/app/service"
	"github.com/jamaalul/proyek1pbl/helper"
	"github.com/jamaalul/proyek1pbl/middleware"
)

func RegisterMedicalRoutes(r fiber.Router, svc *service.MedicalRecordService, jwtMgr *helper.JWTManager, perms *helper.PermissionSet, denylist ...*helper.TokenDenylist) {
	api := r.Group("", middleware.RequireAuth(jwtMgr, denylist...))

	api.Post("/medical-records", middleware.RequirePermission(perms, "medical_record:create"), svc.Create)
	api.Get("/medical-records/me", middleware.RequirePermission(perms, "medical_record:read"), svc.ListMyRecords)
	api.Get("/medical-records/:id", middleware.RequirePermission(perms, "medical_record:read"), svc.GetByID)
	api.Post("/medical-records/:id/prescriptions", middleware.RequirePermission(perms, "medical_record:add_prescription"), svc.AddPrescription)
}
