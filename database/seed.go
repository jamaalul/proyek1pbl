package database

import (
	"context"
	"log"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jamaalul/proyek1pbl/app/model"
	"github.com/jamaalul/proyek1pbl/app/repository"
	"github.com/jamaalul/proyek1pbl/config"
	"github.com/jamaalul/proyek1pbl/helper"
)

// SeedAdmin membuat akun admin pertama jika belum ada admin di database.
func SeedAdmin(ctx context.Context, pool *pgxpool.Pool, userRepo repository.UserRepository) error {
	if pool == nil || userRepo == nil {
		return nil
	}

	email := config.GetEnv("ADMIN_SEED_EMAIL", "")
	password := config.GetEnv("ADMIN_SEED_PASSWORD", "")
	if email == "" || password == "" {
		return nil
	}

	count, err := userRepo.CountAdmins(ctx, nil)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	hash, err := helper.HashPassword(password)
	if err != nil {
		return err
	}

	admin := &model.User{
		FullName:     config.GetEnv("ADMIN_SEED_NAME", "Admin Klinik"),
		Email:        email,
		PasswordHash: hash,
		Role:         model.RoleAdmin,
		IsActive:     true,
	}

	if err := userRepo.Create(ctx, nil, admin); err != nil {
		return err
	}

	log.Printf("[INFO] Admin awal berhasil di-seed (%s)\n", admin.Email)
	return nil
}
