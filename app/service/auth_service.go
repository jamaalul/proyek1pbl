package service

import (
	"errors"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jamaalul/proyek1pbl/app/model"
	"github.com/jamaalul/proyek1pbl/app/repository"
	"github.com/jamaalul/proyek1pbl/helper"
)

type AuthService struct {
	userRepo repository.UserRepository
	jwtMgr   *helper.JWTManager
	denylist *helper.TokenDenylist
}

func NewAuthService(userRepo repository.UserRepository, jwtMgr *helper.JWTManager, denylist *helper.TokenDenylist) *AuthService {
	return &AuthService{
		userRepo: userRepo,
		jwtMgr:   jwtMgr,
		denylist: denylist,
	}
}

func toUserDTO(u *model.User) model.UserDTO {
	return model.UserDTO{
		ID:       u.ID,
		FullName: u.FullName,
		Email:    u.Email,
		Role:     u.Role,
	}
}

func (s *AuthService) Register(c *fiber.Ctx) error {
	var req model.RegisterRequest
	if err := helper.ParseAndValidate(c, &req); err != nil {
		return err
	}

	req.FullName = strings.TrimSpace(req.FullName)
	req.Email = strings.TrimSpace(req.Email)

	hash, err := helper.HashPassword(req.Password)
	if err != nil {
		return helper.ErrInternal(err)
	}

	user := &model.User{
		FullName:     req.FullName,
		Email:        req.Email,
		PasswordHash: hash,
		Role:         model.RolePasien,
		IsActive:     true,
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	if err := s.userRepo.Create(ctx, nil, user); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return helper.ErrConflict("EMAIL_TAKEN", "Email sudah terdaftar")
		}
		return helper.ErrInternal(err)
	}

	return helper.Created(c, "Registrasi berhasil", toUserDTO(user))
}

func (s *AuthService) Login(c *fiber.Ctx) error {
	var req model.LoginRequest
	if err := helper.ParseAndValidate(c, &req); err != nil {
		return err
	}

	req.Email = strings.TrimSpace(req.Email)

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	user, err := s.userRepo.GetByEmail(ctx, nil, req.Email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			helper.VerifyDummyPassword(req.Password)
			return helper.ErrUnauthorized("INVALID_CREDENTIALS", "Email atau password salah")
		}
		return helper.ErrInternal(err)
	}

	if !user.IsActive {
		return helper.ErrUnauthorized("UNAUTHORIZED", "Akun tidak aktif")
	}

	if !helper.VerifyPassword(user.PasswordHash, req.Password) {
		return helper.ErrUnauthorized("INVALID_CREDENTIALS", "Email atau password salah")
	}

	token, expiresAt, _, err := s.jwtMgr.GenerateAccessWithJTI(*user)
	if err != nil {
		return helper.ErrInternal(err)
	}

	return helper.Success(c, fiber.StatusOK, "Login berhasil", model.LoginResponseData{
		Token:     token,
		ExpiresAt: expiresAt,
		User:      toUserDTO(user),
	})
}

func (s *AuthService) Logout(c *fiber.Ctx) error {
	authUser, ok := helper.CurrentUser(c)
	if !ok {
		return helper.ErrUnauthorized("UNAUTHORIZED", "Sesi tidak valid")
	}

	ttl := s.jwtMgr.AccessTTL()
	authHeader := c.Get("Authorization")
	if parts := strings.SplitN(authHeader, " ", 2); len(parts) == 2 {
		if claims, err := s.jwtMgr.ParseTokenClaims(strings.TrimSpace(parts[1])); err == nil && claims.ExpiresAt != nil {
			ttl = time.Until(claims.ExpiresAt.Time)
		}
	}

	if s.denylist != nil && authUser.JTI != "" && ttl > 0 {
		ctx, cancel := helper.RequestContext(c)
		defer cancel()

		if err := s.denylist.Deny(ctx, authUser.JTI, ttl); err != nil {
			return helper.ErrInternal(err)
		}
	}

	return helper.Success(c, fiber.StatusOK, "Logout berhasil", nil)
}

func (s *AuthService) GetMe(c *fiber.Ctx) error {
	authUser, ok := helper.CurrentUser(c)
	if !ok {
		return helper.ErrUnauthorized("UNAUTHORIZED", "Sesi tidak valid")
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	user, err := s.userRepo.GetByID(ctx, nil, authUser.UserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return helper.ErrNotFound("User tidak ditemukan")
		}
		return helper.ErrInternal(err)
	}

	return helper.Success(c, fiber.StatusOK, "Profil berhasil diambil", toUserDTO(user))
}

func (s *AuthService) UpdateMe(c *fiber.Ctx) error {
	authUser, ok := helper.CurrentUser(c)
	if !ok {
		return helper.ErrUnauthorized("UNAUTHORIZED", "Sesi tidak valid")
	}

	var req model.UpdateProfileRequest
	if err := helper.ParseAndValidate(c, &req); err != nil {
		return err
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	user, err := s.userRepo.GetByID(ctx, nil, authUser.UserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return helper.ErrNotFound("User tidak ditemukan")
		}
		return helper.ErrInternal(err)
	}

	user.FullName = strings.TrimSpace(req.FullName)
	if err := s.userRepo.Update(ctx, nil, user); err != nil {
		return helper.ErrInternal(err)
	}

	return helper.Success(c, fiber.StatusOK, "Profil berhasil diperbarui", toUserDTO(user))
}

func (s *AuthService) ChangePassword(c *fiber.Ctx) error {
	authUser, ok := helper.CurrentUser(c)
	if !ok {
		return helper.ErrUnauthorized("UNAUTHORIZED", "Sesi tidak valid")
	}

	var req model.ChangePasswordRequest
	if err := helper.ParseAndValidate(c, &req); err != nil {
		return err
	}

	ctx, cancel := helper.RequestContext(c)
	defer cancel()

	user, err := s.userRepo.GetByID(ctx, nil, authUser.UserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return helper.ErrNotFound("User tidak ditemukan")
		}
		return helper.ErrInternal(err)
	}

	if !helper.VerifyPassword(user.PasswordHash, req.CurrentPassword) {
		return helper.ErrUnprocessable("VALIDATION_ERROR", "Password saat ini tidak sesuai", "current_password")
	}

	newHash, err := helper.HashPassword(req.NewPassword)
	if err != nil {
		return helper.ErrInternal(err)
	}

	if err := s.userRepo.UpdatePassword(ctx, nil, user.ID, newHash); err != nil {
		return helper.ErrInternal(err)
	}

	return helper.Success(c, fiber.StatusOK, "Password berhasil diperbarui", nil)
}
