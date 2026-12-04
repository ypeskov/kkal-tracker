package repositories

import (
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"ypeskov/kkal-tracker/internal/models"
)

// UserSessionRepositoryImpl stores web sessions. It never logs a token hash
type UserSessionRepositoryImpl struct {
	db        *sql.DB
	logger    *slog.Logger
	sqlLoader *SqlLoaderInstance
}

// NewUserSessionRepository creates a new web session repository
func NewUserSessionRepository(db *sql.DB, dialect Dialect, logger *slog.Logger) *UserSessionRepositoryImpl {
	return &UserSessionRepositoryImpl{
		db:        db,
		logger:    logger.With("repository", "user_session"),
		sqlLoader: NewSqlLoader(dialect),
	}
}

// Create stores a new session whose login time and last use are now
func (r *UserSessionRepositoryImpl) Create(userID int, tokenHash string, now time.Time) (*models.UserSession, error) {
	result, err := r.exec(QueryCreateUserSession, userID, tokenHash, now.UnixMilli(), now.UnixMilli())
	if err != nil {
		r.logger.Error("Failed to insert session", "error", err, "user_id", userID)
		return nil, err
	}

	id, err := result.LastInsertId()
	if err != nil {
		r.logger.Error("Failed to get last insert ID", "error", err)
		return nil, err
	}

	// The same precision as a row read back from the database
	stored := time.UnixMilli(now.UnixMilli())
	r.logger.Debug("Session created", "id", id, "user_id", userID)
	return &models.UserSession{
		ID:         int(id),
		UserID:     userID,
		TokenHash:  tokenHash,
		CreatedAt:  stored,
		LastUsedAt: stored,
	}, nil
}

// GetByTokenHash returns the session whose current or previous token has this hash
func (r *UserSessionRepositoryImpl) GetByTokenHash(tokenHash string) (*models.UserSession, error) {
	return r.getSession(QueryGetUserSessionByTokenHash, tokenHash, tokenHash)
}

// GetByRetiredTokenHash returns the session one of whose retired tokens has this hash
func (r *UserSessionRepositoryImpl) GetByRetiredTokenHash(tokenHash string) (*models.UserSession, error) {
	return r.getSession(QueryGetUserSessionByRetiredHash, tokenHash)
}

// getSession runs a query that selects one session, ErrNotFound when there is none
func (r *UserSessionRepositoryImpl) getSession(queryName string, args ...any) (*models.UserSession, error) {
	query, err := r.sqlLoader.Load(queryName)
	if err != nil {
		r.logger.Error("Failed to load query", "error", err)
		return nil, err
	}

	var session models.UserSession
	var previousTokenHash sql.NullString
	var rotatedAt sql.NullInt64
	var createdAt, lastUsedAt int64

	err = r.db.QueryRow(query, args...).Scan(
		&session.ID,
		&session.UserID,
		&session.TokenHash,
		&previousTokenHash,
		&rotatedAt,
		&createdAt,
		&lastUsedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		r.logger.Error("Failed to get session", "error", err)
		return nil, err
	}

	session.PreviousTokenHash = previousTokenHash.String
	if rotatedAt.Valid {
		rotated := time.UnixMilli(rotatedAt.Int64)
		session.RotatedAt = &rotated
	}
	session.CreatedAt = time.UnixMilli(createdAt)
	session.LastUsedAt = time.UnixMilli(lastUsedAt)

	return &session, nil
}

// Rotate replaces the current token of the session while currentTokenHash is still the current one, and reports
// whether this call did the rotation. The current token becomes the previous one; the old previous one is retired
// in the same transaction
func (r *UserSessionRepositoryImpl) Rotate(id int, currentTokenHash, newTokenHash string, now time.Time,
	keepRetired int) (bool, error) {
	at := now.UnixMilli()
	rotated, err := r.inTx(
		txStatement{query: QueryRetireUserSessionPrevious, args: []any{at, id, currentTokenHash}},
		txStatement{query: QueryRotateUserSession, args: []any{newTokenHash, at, at, id, currentTokenHash}, cas: true},
		txStatement{query: QueryPruneRetiredTokens, args: []any{id, id, keepRetired}},
	)
	if err != nil {
		r.logger.Error("Failed to rotate session", "error", err, "id", id)
	}
	return rotated, err
}

// RotateFromPrevious replaces the current token of the session while currentTokenHash and previousTokenHash are
// still its current and previous ones, and reports whether this call did it. The previous token stays; the
// replaced current one is retired in the same transaction
func (r *UserSessionRepositoryImpl) RotateFromPrevious(id int, currentTokenHash, previousTokenHash, newTokenHash string,
	now time.Time, keepRetired int) (bool, error) {
	at := now.UnixMilli()
	rotated, err := r.inTx(
		txStatement{query: QueryRetireUserSessionCurrent, args: []any{at, id, currentTokenHash, previousTokenHash}},
		txStatement{query: QueryRotateUserSessionFromPrev,
			args: []any{newTokenHash, at, at, id, currentTokenHash, previousTokenHash}, cas: true},
		txStatement{query: QueryPruneRetiredTokens, args: []any{id, id, keepRetired}},
	)
	if err != nil {
		r.logger.Error("Failed to rotate session from the previous token", "error", err, "id", id)
	}
	return rotated, err
}

type txStatement struct {
	query string
	args  []any
	// cas marks the compare-and-swap: the transaction goes on only when it changed exactly one row
	cas bool
}

// inTx runs the statements in one transaction. It commits and reports true when the compare-and-swap statement
// changed exactly one row; otherwise it rolls back at that statement and reports false
func (r *UserSessionRepositoryImpl) inTx(statements ...txStatement) (bool, error) {
	tx, err := r.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	for _, statement := range statements {
		query, err := r.sqlLoader.Load(statement.query)
		if err != nil {
			return false, err
		}
		result, err := tx.Exec(query, statement.args...)
		if err != nil {
			return false, err
		}
		if statement.cas {
			rowsAffected, err := result.RowsAffected()
			if err != nil || rowsAffected != 1 {
				return false, err
			}
		}
	}
	return true, tx.Commit()
}

// Delete removes the session; a missing row is not an error
func (r *UserSessionRepositoryImpl) Delete(id int) error {
	if _, err := r.exec(QueryDeleteUserSession, id); err != nil {
		r.logger.Error("Failed to delete session", "error", err, "id", id)
		return err
	}
	return nil
}

// DeleteByTokenHash removes the session whose current, previous or a retired token has this hash
func (r *UserSessionRepositoryImpl) DeleteByTokenHash(tokenHash string) (int64, error) {
	count, err := r.deleteRows(QueryDeleteUserSessionByTokenHash, tokenHash, tokenHash, tokenHash)
	if err != nil {
		r.logger.Error("Failed to delete session by token", "error", err)
	}
	return count, err
}

// DeleteByUserID removes every session of the user
func (r *UserSessionRepositoryImpl) DeleteByUserID(userID int) (int64, error) {
	count, err := r.deleteRows(QueryDeleteUserSessionsByUserID, userID)
	if err != nil {
		r.logger.Error("Failed to delete sessions of user", "error", err, "user_id", userID)
	}
	return count, err
}

// DeleteLeastRecentlyUsed keeps the keep most recently used sessions of the user and removes the others
func (r *UserSessionRepositoryImpl) DeleteLeastRecentlyUsed(userID, keep int) (int64, error) {
	count, err := r.deleteRows(QueryDeleteLeastRecentlyUsed, userID, userID, keep)
	if err != nil {
		r.logger.Error("Failed to delete the least recently used sessions", "error", err, "user_id", userID)
	}
	return count, err
}

// DeleteExpired removes the sessions of all users last used at or before lastUsedAtOrBefore or created at or before
// createdAtOrBefore
func (r *UserSessionRepositoryImpl) DeleteExpired(lastUsedAtOrBefore, createdAtOrBefore time.Time) (int64, error) {
	count, err := r.deleteRows(QueryDeleteExpiredUserSessions, lastUsedAtOrBefore.UnixMilli(), createdAtOrBefore.UnixMilli())
	if err != nil {
		r.logger.Error("Failed to delete expired sessions", "error", err)
	}
	return count, err
}

// exec loads the named query and runs it
func (r *UserSessionRepositoryImpl) exec(queryName string, args ...any) (sql.Result, error) {
	query, err := r.sqlLoader.Load(queryName)
	if err != nil {
		return nil, err
	}
	return r.db.Exec(query, args...)
}

// deleteRows runs the named DELETE and returns the number of deleted rows
func (r *UserSessionRepositoryImpl) deleteRows(queryName string, args ...any) (int64, error) {
	result, err := r.exec(queryName, args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
