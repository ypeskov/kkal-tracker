package repositories

import (
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"ypeskov/kkal-tracker/internal/models"
)

type WeightHistoryRepositoryImpl struct {
	db        *sql.DB
	logger    *slog.Logger
	sqlLoader *SqlLoaderInstance
}

func NewWeightHistoryRepository(db *sql.DB, logger *slog.Logger, dialect Dialect) *WeightHistoryRepositoryImpl {
	sqlLoader := NewSqlLoader(dialect)

	return &WeightHistoryRepositoryImpl{
		db:        db,
		logger:    logger,
		sqlLoader: sqlLoader,
	}
}

// weightEntryRow is a row of weight_history with the columns id, user_id, weight, recorded_at, created_at:
// *sql.Row and *sql.Rows
type weightEntryRow interface {
	Scan(dest ...any) error
}

// scanWeightEntry reads an entry the same way for every query, so that the answer of a write (RETURNING) and a
// read of the same row cannot differ
func scanWeightEntry(row weightEntryRow) (*models.WeightHistory, error) {
	var entry models.WeightHistory
	if err := row.Scan(&entry.ID, &entry.UserID, &entry.Weight, &entry.RecordedAt, &entry.CreatedAt); err != nil {
		return nil, err
	}
	return &entry, nil
}

// writtenTime is the recorded_at a write stores: the date that was passed, or the current time without one
func writtenTime(recordedAt *time.Time) time.Time {
	if recordedAt != nil {
		return *recordedAt
	}
	return time.Now()
}

func (r *WeightHistoryRepositoryImpl) GetByUserID(userID int) ([]*models.WeightHistory, error) {
	r.logger.Debug("Getting weight history", slog.Int("user_id", userID))

	query, err := r.sqlLoader.Load(QueryGetWeightHistory)
	if err != nil {
		return nil, err
	}

	rows, err := r.db.Query(query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var history []*models.WeightHistory
	for rows.Next() {
		entry, err := scanWeightEntry(rows)
		if err != nil {
			return nil, err
		}
		history = append(history, entry)
	}

	return history, rows.Err()
}

func (r *WeightHistoryRepositoryImpl) GetByUserIDAndDateRange(userID int, dateFrom, dateTo string) ([]*models.WeightHistory, error) {
	r.logger.Debug("Getting weight history by date range",
		slog.Int("user_id", userID),
		slog.String("date_from", dateFrom),
		slog.String("date_to", dateTo))

	query, err := r.sqlLoader.Load(QueryGetWeightHistoryByDateRange)
	if err != nil {
		return nil, err
	}

	rows, err := r.db.Query(query, userID, dateFrom, dateTo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var history []*models.WeightHistory
	for rows.Next() {
		entry, err := scanWeightEntry(rows)
		if err != nil {
			return nil, err
		}
		history = append(history, entry)
	}

	return history, rows.Err()
}

func (r *WeightHistoryRepositoryImpl) GetLatestByUserID(userID int) (*models.WeightHistory, error) {
	r.logger.Debug("Getting latest weight history", slog.Int("user_id", userID))

	query, err := r.sqlLoader.Load(QueryGetLatestWeightHistory)
	if err != nil {
		return nil, err
	}

	entry, err := scanWeightEntry(r.db.QueryRow(query, userID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil // No weight history yet
		}
		return nil, err
	}

	return entry, nil
}

func (r *WeightHistoryRepositoryImpl) GetLatestByUserIDOnOrBefore(userID int, date string) (*models.WeightHistory, error) {
	r.logger.Debug("Getting latest weight history on or before a day", slog.Int("user_id", userID), slog.String("date", date))

	query, err := r.sqlLoader.Load(QueryGetLatestWeightHistoryOnOrBefore)
	if err != nil {
		return nil, err
	}

	entry, err := scanWeightEntry(r.db.QueryRow(query, userID, date))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil // Nothing recorded by that day
		}
		return nil, err
	}

	return entry, nil
}

func (r *WeightHistoryRepositoryImpl) Create(userID int, weight float64, recordedAt *time.Time) (*models.WeightHistory, error) {
	r.logger.Debug("Creating weight history entry",
		slog.Int("user_id", userID),
		slog.Float64("weight", weight))

	query, err := r.sqlLoader.Load(QueryCreateWeightHistory)
	if err != nil {
		return nil, err
	}

	// The answer is the stored row, read by the statement that writes it: there is no second query that could
	// fail after the insert and make a client repeat it
	return scanWeightEntry(r.db.QueryRow(query, userID, weight, writtenTime(recordedAt)))
}

func (r *WeightHistoryRepositoryImpl) Update(id, userID int, weight float64, recordedAt *time.Time) (*models.WeightHistory, error) {
	r.logger.Debug("Updating weight history entry",
		slog.Int("id", id),
		slog.Int("user_id", userID),
		slog.Float64("weight", weight))

	query, err := r.sqlLoader.Load(QueryUpdateWeightHistory)
	if err != nil {
		return nil, err
	}

	// The answer is the stored row (RETURNING), with the created_at of the entry; no row means that the entry
	// does not exist or belongs to another user
	entry, err := scanWeightEntry(r.db.QueryRow(query, weight, writtenTime(recordedAt), id, userID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	return entry, nil
}

func (r *WeightHistoryRepositoryImpl) Delete(id, userID int) error {
	r.logger.Debug("Deleting weight history entry",
		slog.Int("id", id),
		slog.Int("user_id", userID))

	query, err := r.sqlLoader.Load(QueryDeleteWeightHistory)
	if err != nil {
		return err
	}

	result, err := r.db.Exec(query, id, userID)
	if err != nil {
		return err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}

	if rowsAffected == 0 {
		return ErrNotFound
	}

	return nil
}
