-- +goose Up
-- +goose StatementBegin
-- Refresh tokens that are neither the current nor the previous token of their session any more (sha256 hashes).
-- Presenting one is proven reuse of a stolen token: the session is revoked. Rows go with their session
-- (ON DELETE CASCADE), also when the login clean-up deletes expired sessions. retired_at is Unix milliseconds
CREATE TABLE user_session_retired_tokens (
    token_hash TEXT PRIMARY KEY,
    session_id INTEGER NOT NULL,
    retired_at INTEGER NOT NULL,
    FOREIGN KEY (session_id) REFERENCES user_sessions(id) ON DELETE CASCADE
);
CREATE INDEX idx_user_session_retired_tokens_session_id ON user_session_retired_tokens(session_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_user_session_retired_tokens_session_id;
DROP TABLE IF EXISTS user_session_retired_tokens;
-- +goose StatementEnd
