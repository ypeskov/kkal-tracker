package repositories

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"ypeskov/kkal-tracker/internal/database"
	"ypeskov/kkal-tracker/internal/models"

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

// storedWeightEntry reads the entry back through the list query, the way every read route does
func storedWeightEntry(t *testing.T, repo *WeightHistoryRepositoryImpl, userID, id int) *models.WeightHistory {
	t.Helper()
	history, err := repo.GetByUserID(userID)
	if err != nil {
		t.Fatalf("GetByUserID: %v", err)
	}
	for _, entry := range history {
		if entry.ID == id {
			return entry
		}
	}
	t.Fatalf("entry %d is not in the history of user %d", id, userID)
	return nil
}

// sameAsStored fails unless the answer of a write is exactly the row a read returns: the same values and the same
// JSON, so no client can tell the two apart
func sameAsStored(t *testing.T, what string, repo *WeightHistoryRepositoryImpl, got *models.WeightHistory) *models.WeightHistory {
	t.Helper()
	stored := storedWeightEntry(t, repo, got.UserID, got.ID)
	if got.ID != stored.ID || got.UserID != stored.UserID || got.Weight != stored.Weight ||
		!got.RecordedAt.Equal(stored.RecordedAt) || !got.CreatedAt.Equal(stored.CreatedAt) {
		t.Errorf("%s = %+v, want the stored row %+v", what, got, stored)
	}
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	storedJSON, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotJSON) != string(storedJSON) {
		t.Errorf("%s as JSON = %s, want the stored row %s", what, gotJSON, storedJSON)
	}
	if got.CreatedAt.IsZero() {
		t.Errorf("%s has a zero created_at", what)
	}
	return stored
}

// Create with a date answers the stored row: the day that was passed and the created_at of the column, not "now"
func TestWeightHistoryCreateReturnsTheStoredRow(t *testing.T) {
	repo, userID := newWeightHistoryRepository(t)

	day := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	before := time.Now().Add(-2 * time.Second)
	created, err := repo.Create(userID, 100, &day)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID == 0 || created.UserID != userID || created.Weight != 100 {
		t.Errorf("created entry = %+v, want a new entry of user %d with weight 100", created, userID)
	}
	if !created.RecordedAt.Equal(day) {
		t.Errorf("recorded_at = %v, want the day that was passed, %v", created.RecordedAt, day)
	}
	// created_at is the column default: the time of the insert in whole seconds, not the Go clock
	if created.CreatedAt.Before(before) || created.CreatedAt.After(time.Now().Add(2*time.Second)) || created.CreatedAt.Nanosecond() != 0 {
		t.Errorf("created_at = %v, want the column value of the insert (whole seconds)", created.CreatedAt)
	}
	sameAsStored(t, "Create with a date", repo, created)

	// A second entry gets its own id and row
	other := time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)
	second, err := repo.Create(userID, 99.5, &other)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if second.ID == created.ID {
		t.Errorf("the second entry has the id of the first, %d", second.ID)
	}
	sameAsStored(t, "the second Create", repo, second)
}

// Create without a date stores the current time and answers that stored time
func TestWeightHistoryCreateWithoutRecordedAt(t *testing.T) {
	repo, userID := newWeightHistoryRepository(t)

	before := time.Now()
	created, err := repo.Create(userID, 80.5, nil)
	after := time.Now()
	if err != nil {
		t.Fatalf("Create with a nil recordedAt: %v", err)
	}
	if created.RecordedAt.Before(before) || created.RecordedAt.After(after) {
		t.Errorf("recorded_at = %v, want the time of the insert (%v .. %v)", created.RecordedAt, before, after)
	}
	sameAsStored(t, "Create without a date", repo, created)
}

// Update answers the stored row: the new values and the created_at the entry got when it was created
func TestWeightHistoryUpdateReturnsTheStoredRow(t *testing.T) {
	repo, userID := newWeightHistoryRepository(t)

	day := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	created, err := repo.Create(userID, 80.5, &day)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// An entry created earlier: the edit must answer this time, not the time of the edit
	createdAt := time.Date(2025, 12, 31, 8, 30, 0, 0, time.UTC)
	if _, err := repo.db.Exec(`UPDATE weight_history SET created_at = ? WHERE id = ?`, "2025-12-31 08:30:00", created.ID); err != nil {
		t.Fatal(err)
	}
	if stored := storedWeightEntry(t, repo, userID, created.ID); !stored.CreatedAt.Equal(createdAt) {
		t.Fatalf("created_at of the fixture = %v, want %v", stored.CreatedAt, createdAt)
	}

	newDay := time.Date(2026, 1, 16, 0, 0, 0, 0, time.UTC)
	for name, recordedAt := range map[string]*time.Time{"with a date": &newDay, "without a date": nil} {
		updated, err := repo.Update(created.ID, userID, 79.9, recordedAt)
		if err != nil {
			t.Fatalf("Update %s: %v", name, err)
		}
		if updated.ID != created.ID || updated.UserID != userID || updated.Weight != 79.9 {
			t.Errorf("Update %s = %+v, want entry %d of user %d with weight 79.9", name, updated, created.ID, userID)
		}
		if recordedAt != nil && !updated.RecordedAt.Equal(*recordedAt) {
			t.Errorf("Update %s: recorded_at = %v, want %v", name, updated.RecordedAt, *recordedAt)
		}
		if !updated.CreatedAt.Equal(createdAt) {
			t.Errorf("Update %s: created_at = %v, want it unchanged, %v", name, updated.CreatedAt, createdAt)
		}
		sameAsStored(t, "Update "+name, repo, updated)
	}
}

// A database error of a write is that error: an Update that fails is not "not found", and nothing is answered
func TestWeightHistoryWriteErrors(t *testing.T) {
	repo, userID := newWeightHistoryRepository(t)

	day := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	created, err := repo.Create(userID, 80.5, &day)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := repo.db.Exec(`ALTER TABLE weight_history RENAME TO weight_history_gone`); err != nil {
		t.Fatal(err)
	}

	if entry, err := repo.Update(created.ID, userID, 80, &day); err == nil || errors.Is(err, ErrNotFound) || entry != nil {
		t.Errorf("Update with a failing database = %+v, %v; want the database error, not ErrNotFound", entry, err)
	}
	if entry, err := repo.Create(userID, 81, &day); err == nil || entry != nil {
		t.Errorf("Create with a failing database = %+v, %v; want the database error", entry, err)
	}
}
