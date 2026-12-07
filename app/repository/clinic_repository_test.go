package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Only Query and the row iteration methods are used by these list operations.
type failedListDB struct{ DBTX }
type failedListRows struct{ pgx.Rows }

var errListRead = errors.New("row stream interrupted")

func (failedListDB) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return failedListRows{}, nil
}
func (failedListRows) Next() bool { return false }
func (failedListRows) Close()     {}
func (failedListRows) Err() error { return errListRead }

func TestClinicRepository_ListRowErrors(t *testing.T) {
	r := NewClinicRepository(nil)
	ctx := context.Background()
	db := failedListDB{}
	for _, tc := range []struct {
		name string
		list func() error
	}{
		{"polyclinics", func() error { _, err := r.ListPolyclinics(ctx, db); return err }},
		{"doctors", func() error { _, err := r.ListDoctors(ctx, db, nil); return err }},
		{"schedules", func() error { _, err := r.ListSchedules(ctx, db, nil, nil, "", "", ""); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.list(); !errors.Is(err, errListRead) {
				t.Fatalf("expected row error, got %v", err)
			}
		})
	}
}
