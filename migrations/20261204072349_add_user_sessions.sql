-- +goose Up
-- +goose StatementBegin
-- Web sessions: one row per login. Only sha256 hashes of the refresh token are stored.
-- Times are Unix milliseconds (UTC), so they compare as numbers in SQL whatever the driver's time format is
CREATE TABLE user_sessions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL,
    -- The current refresh token
    token_hash TEXT NOT NULL,
    -- The token replaced by the last rotation and the time of that rotation (NULL until the first rotation)
    previous_token_hash TEXT,
    rotated_at INTEGER,
    -- Login time (absolute timeout) and the last successful rotation or the login (idle timeout)
    created_at INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX idx_user_sessions_token_hash ON user_sessions(token_hash);
CREATE INDEX idx_user_sessions_previous_token_hash ON user_sessions(previous_token_hash);
CREATE INDEX idx_user_sessions_user_id ON user_sessions(user_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_user_sessions_user_id;
DROP INDEX IF EXISTS idx_user_sessions_previous_token_hash;
DROP INDEX IF EXISTS idx_user_sessions_token_hash;
DROP TABLE IF EXISTS user_sessions;
-- +goose StatementEnd
