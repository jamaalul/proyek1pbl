package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jamaalul/proyek1pbl/app/model"
)

type UserRepository interface {
	Create(ctx context.Context, db DBTX, user *model.User) error
	GetByID(ctx context.Context, db DBTX, id int64) (*model.User, error)
	GetByEmail(ctx context.Context, db DBTX, email string) (*model.User, error)
	Update(ctx context.Context, db DBTX, user *model.User) error
	UpdatePassword(ctx context.Context, db DBTX, id int64, newHash string) error
	CountAdmins(ctx context.Context, db DBTX) (int, error)
}

type userPostgresRepository struct {
	pool *pgxpool.Pool
}

func NewUserRepository(pool *pgxpool.Pool) UserRepository {
	return &userPostgresRepository{pool: pool}
}

func (r *userPostgresRepository) executor(db DBTX) (DBTX, error) {
	if db != nil {
		return db, nil
	}
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}
	return r.pool, nil
}

func (r *userPostgresRepository) Create(ctx context.Context, db DBTX, user *model.User) error {
	exec, err := r.executor(db)
	if err != nil {
		return err
	}

	return exec.QueryRow(ctx,
		`INSERT INTO users (full_name, email, password_hash, role, is_active)
		 VALUES ($1, $2, $3, $4, $5)
		 RETURNING id, created_at, updated_at`,
		user.FullName, user.Email, user.PasswordHash, string(user.Role), user.IsActive,
	).Scan(&user.ID, &user.CreatedAt, &user.UpdatedAt)
}

func (r *userPostgresRepository) GetByID(ctx context.Context, db DBTX, id int64) (*model.User, error) {
	exec, err := r.executor(db)
	if err != nil {
		return nil, err
	}

	var u model.User
	var role string
	err = exec.QueryRow(ctx,
		`SELECT id, full_name, email, password_hash, role, is_active, created_at, updated_at
		 FROM users
		 WHERE id = $1`,
		id,
	).Scan(&u.ID, &u.FullName, &u.Email, &u.PasswordHash, &role, &u.IsActive, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, err
	}
	u.Role = model.Role(role)
	return &u, nil
}

func (r *userPostgresRepository) GetByEmail(ctx context.Context, db DBTX, email string) (*model.User, error) {
	exec, err := r.executor(db)
	if err != nil {
		return nil, err
	}

	var u model.User
	var role string
	err = exec.QueryRow(ctx,
		`SELECT id, full_name, email, password_hash, role, is_active, created_at, updated_at
		 FROM users
		 WHERE LOWER(email) = LOWER($1)`,
		email,
	).Scan(&u.ID, &u.FullName, &u.Email, &u.PasswordHash, &role, &u.IsActive, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, err
	}
	u.Role = model.Role(role)
	return &u, nil
}

func (r *userPostgresRepository) Update(ctx context.Context, db DBTX, user *model.User) error {
	exec, err := r.executor(db)
	if err != nil {
		return err
	}

	return exec.QueryRow(ctx,
		`UPDATE users
		 SET full_name = $1, updated_at = now()
		 WHERE id = $2
		 RETURNING updated_at`,
		user.FullName, user.ID,
	).Scan(&user.UpdatedAt)
}

func (r *userPostgresRepository) UpdatePassword(ctx context.Context, db DBTX, id int64, newHash string) error {
	exec, err := r.executor(db)
	if err != nil {
		return err
	}

	_, err = exec.Exec(ctx,
		`UPDATE users
		 SET password_hash = $1, updated_at = now()
		 WHERE id = $2`,
		newHash, id,
	)
	return err
}

func (r *userPostgresRepository) CountAdmins(ctx context.Context, db DBTX) (int, error) {
	exec, err := r.executor(db)
	if err != nil {
		return 0, err
	}

	var count int
	err = exec.QueryRow(ctx,
		`SELECT COUNT(*) FROM users WHERE role = 'admin'`,
	).Scan(&count)
	return count, err
}
