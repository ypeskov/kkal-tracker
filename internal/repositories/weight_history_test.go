package repositories

import (
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"ypeskov/kkal-tracker/internal/database"

	"github.com/pressly/goose/v3"
)

// newWeightHistoryRepository returns the repository on a fresh migrated SQLite database and the ID of a user in it
func newWeightHistoryRepository(t *testing.T) (*WeightHistoryRepositoryImpl, int) {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	databasePath := filepath.Join(t.TempDir(), "app.db")
	goose.SetLogger(goose.NopLogger())
	if err := database.MigrateUp(databasePath, filepath.Join("..", "..", database.MigrationsDir), logger); err != nil {
		t.Fatalf("failed to run migrations: %v", err)
	}
	db, err := database.New(databasePath, logger)
	if err != nil {
		t.Fatalf("failed to open database: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	result, err := db.Exec(`INSERT INTO users (email, password_hash) VALUES (?, ?)`, "weight@example.com", "hash")
	if err != nil {
		t.Fatalf("failed to create the user: %v", err)
	}
	userID, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return NewWeightHistoryRepository(db, logger, DialectSQLite), int(userID)
}

// Update without a date writes the current time and returns that time, not a nil dereference
func TestWeightHistoryUpdateWithoutRecordedAt(t *testing.T) {
	repo, userID := newWeightHistoryRepository(t)

	day := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	created, err := repo.Create(userID, 80.5, &day)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	before := time.Now()
	updated, err := repo.Update(created.ID, userID, 80, nil)
	after := time.Now()
	if err != nil {
		t.Fatalf("Update with a nil recordedAt: %v", err)
	}
	if updated.ID != created.ID || updated.UserID != userID || updated.Weight != 80 {
		t.Errorf("updated entry = %+v, want entry %d of user %d with weight 80", updated, created.ID, userID)
	}
	if updated.RecordedAt.Before(before) || updated.RecordedAt.After(after) {
		t.Errorf("recorded_at = %v, want the time of the update (%v .. %v)", updated.RecordedAt, before, after)
	}

	stored, err := repo.GetLatestByUserID(userID)
	if err != nil || stored == nil {
		t.Fatalf("GetLatestByUserID: %v, %v", stored, err)
	}
	if stored.Weight != 80 || !stored.RecordedAt.Equal(updated.RecordedAt) {
		t.Errorf("stored entry = %v at %v, want 80 at the returned time %v", stored.Weight, stored.RecordedAt, updated.RecordedAt)
	}
}

// Update with a date keeps writing and returning that date
func TestWeightHistoryUpdateWithRecordedAt(t *testing.T) {
	repo, userID := newWeightHistoryRepository(t)

	created, err := repo.Create(userID, 80.5, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	day := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	updated, err := repo.Update(created.ID, userID, 79.9, &day)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Weight != 79.9 || !updated.RecordedAt.Equal(day) {
		t.Errorf("updated entry = %+v, want 79.9 on %v", updated, day)
	}
	stored, err := repo.GetByUserIDAndDateRange(userID, "2026-01-15", "2026-01-15")
	if err != nil || len(stored) != 1 || stored[0].ID != created.ID || !stored[0].RecordedAt.Equal(day) {
		t.Errorf("entries of the day = %+v (%v), want the updated entry", stored, err)
	}
}

// An entry that does not exist or belongs to another user is not found, with and without a date
func TestWeightHistoryUpdateNotFound(t *testing.T) {
	repo, userID := newWeightHistoryRepository(t)

	created, err := repo.Create(userID, 80.5, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	day := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)

	for _, recordedAt := range []*time.Time{nil, &day} {
		if _, err := repo.Update(created.ID+1, userID, 70, recordedAt); !errors.Is(err, ErrNotFound) {
			t.Errorf("Update of a missing entry: %v, want ErrNotFound", err)
		}
		if _, err := repo.Update(created.ID, userID+1, 70, recordedAt); !errors.Is(err, ErrNotFound) {
			t.Errorf("Update of another user's entry: %v, want ErrNotFound", err)
		}
	}
	if stored, err := repo.GetLatestByUserID(userID); err != nil || stored.Weight != 80.5 {
		t.Errorf("stored entry = %+v (%v), want it unchanged", stored, err)
	}
}
