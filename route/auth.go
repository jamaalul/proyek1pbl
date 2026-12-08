package route

import (
	"github.com/gofiber/fiber/v2"
	"github.com/jamaalul/proyek1pbl/app/service"
	"github.com/jamaalul/proyek1pbl/helper"
	"github.com/jamaalul/proyek1pbl/middleware"
)

func RegisterAuthRoutes(r fiber.Router, authSvc *service.AuthService, jwtMgr *helper.JWTManager, denylist ...*helper.TokenDenylist) {
	r.Post("/auth/register", middleware.LoginRateLimiter(), middleware.RequireJSON, authSvc.Register)
	r.Post("/auth/login", middleware.LoginRateLimiter(), middleware.RequireJSON, authSvc.Login)

	auth := r.Group("", middleware.RequireAuth(jwtMgr, denylist...))
	auth.Post("/auth/logout", authSvc.Logout)
	auth.Get("/me", authSvc.GetMe)
	auth.Put("/me", middleware.RequireJSON, authSvc.UpdateMe)
	auth.Put("/me/password", middleware.RequireJSON, authSvc.ChangePassword)
}
