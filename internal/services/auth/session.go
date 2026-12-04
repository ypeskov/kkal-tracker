package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"ypeskov/kkal-tracker/internal/models"
	"ypeskov/kkal-tracker/internal/repositories"
)

// Web sessions: a short access JWT (auth.AccessTokenTTL) plus an opaque refresh token that is rotated on every
// refresh. Only the sha256 hash of a refresh token is stored; the raw token and its hash are never logged.
// A session knows its current token, the previous one and the retired ones (every token that left that pair).
// Presenting a retired token is proven reuse: its successor was delivered and used, so two parties hold the session
const (
	// SessionIdleTimeout ends a session that has not been refreshed for this long
	SessionIdleTimeout = 30 * 24 * time.Hour
	// SessionAbsoluteTimeout ends a session this long after the login, whatever the activity
	SessionAbsoluteTimeout = 90 * 24 * time.Hour
	// RefreshGracePeriod is how long the token replaced by a rotation gets an access token without a new refresh
	// token (two tabs, a retried request). Later the previous token rotates the session again: its holder may never
	// have received the answer of the last rotation
	RefreshGracePeriod = 10 * time.Second
	// MaxSessionsPerUser is the number of sessions a user keeps after a login; the least recently used go
	MaxSessionsPerUser = 50
	// MaxRetiredTokensPerSession is the number of retired tokens a session keeps (the newest; older ones are deleted
	// at every rotation). 3000 rotations are about a month of refreshes every 15 minutes; a token retired before
	// that is an ordinary unknown token (401 without revocation). It bounds the table at 150 000 rows per user
	MaxRetiredTokensPerSession = 3000

	refreshTokenBytes = 32
)

// SessionTokens is the result of a login or a refresh
type SessionTokens struct {
	User        *models.User
	AccessToken string
	// RefreshToken is the new refresh token for the cookie; empty when the cookie stays as it is (the grace window)
	RefreshToken string
	// RefreshTokenTTL is the remaining lifetime of the session (the cookie's Max-Age); zero with no RefreshToken
	RefreshTokenTTL time.Duration
}

// RefreshTokenReuseError reports a retired refresh token: proven reuse of a stolen token. When the session was
// deleted (RevokeErr nil) it matches ErrInvalidSession with errors.Is, so the client gets the same answer as for
// any other invalid session. When the deletion failed it unwraps to that storage error instead (a 500 that keeps
// the cookie), but the reuse is still reported
type RefreshTokenReuseError struct {
	UserID    int
	SessionID int
	// RevokeErr is the failure of deleting the session, nil when it was deleted
	RevokeErr error
}

func (e *RefreshTokenReuseError) Error() string {
	if e.RevokeErr != nil {
		return fmt.Sprintf("reuse of a retired refresh token (user %d, session %d), revocation failed: %v",
			e.UserID, e.SessionID, e.RevokeErr)
	}
	return fmt.Sprintf("reuse of a retired refresh token (user %d, session %d)", e.UserID, e.SessionID)
}

func (e *RefreshTokenReuseError) Is(target error) bool {
	return target == ErrInvalidSession && e.RevokeErr == nil
}

func (e *RefreshTokenReuseError) Unwrap() error {
	return e.RevokeErr
}

// Refresh exchanges a refresh token for a new access token. refreshTokens are the refresh cookies of the request
// in their order; the one that belongs to a session is used, see findSession (a cookie planted for a parent domain
// may come first). allow, when not nil, is the per-session rate limit: it is asked before anything changes, and a refusal
// is ErrRefreshRateLimited. Of concurrent refreshes with the same token exactly one rotates it; the others see it
// as the previous token within the grace window
func (s *Service) Refresh(refreshTokens []string, allow func(sessionID int) bool) (*SessionTokens, error) {
	tokenHash, session, retired, err := s.findSession(refreshTokens)
	if err != nil {
		return nil, err
	}
	if !retired && allow != nil && !allow(session.ID) {
		s.logger.Warn("Refresh rate limit exceeded", "session_id", session.ID, "user_id", session.UserID)
		return nil, ErrRefreshRateLimited
	}

	// The second pass runs only when a concurrent request changed the session between the read and the update
	for pass := range 2 {
		if pass > 0 {
			if session, retired, err = s.lookupSession(tokenHash); err != nil {
				return nil, err
			}
		}
		tokens, done, err := s.refreshSession(session, tokenHash, retired)
		if done {
			return tokens, err
		}
		s.logger.Debug("Refresh lost the rotation race", "session_id", session.ID)
	}

	// Both passes lost the race: not expected, refused
	s.logger.Debug("Refresh failed - rotation race lost twice")
	return nil, ErrInvalidSession
}

// findSession returns the refresh token that belongs to a session, with its hash and whether it is a retired token
// of that session. A current or previous token of any of the cookies wins over a retired one, so that a planted
// cookie with a retired token cannot revoke the session of the real cookie behind it; among equal matches the
// first cookie wins. ErrInvalidSession when no cookie belongs to a session
func (s *Service) findSession(refreshTokens []string) (string, *models.UserSession, bool, error) {
	var hashes []string
	for _, token := range refreshTokens {
		if token != "" {
			hashes = append(hashes, hashRefreshToken(token))
		}
	}

	for _, tokenHash := range hashes {
		session, err := s.sessionRepo.GetByTokenHash(tokenHash)
		if err == nil {
			return tokenHash, session, false, nil
		}
		if !errors.Is(err, repositories.ErrNotFound) {
			s.logger.Error("Failed to get session", "error", err)
			return "", nil, false, err
		}
	}
	for _, tokenHash := range hashes {
		session, err := s.sessionRepo.GetByRetiredTokenHash(tokenHash)
		if err == nil {
			return tokenHash, session, true, nil
		}
		if !errors.Is(err, repositories.ErrNotFound) {
			s.logger.Error("Failed to get session of a retired token", "error", err)
			return "", nil, false, err
		}
	}

	s.logger.Debug("Refresh failed - no known token", "cookies", len(refreshTokens))
	return "", nil, false, ErrInvalidSession
}

// lookupSession returns the session of the token hash and whether the hash is a retired token of it.
// ErrInvalidSession when no session knows the hash
func (s *Service) lookupSession(tokenHash string) (*models.UserSession, bool, error) {
	session, err := s.sessionRepo.GetByTokenHash(tokenHash)
	if err == nil {
		return session, false, nil
	}
	if !errors.Is(err, repositories.ErrNotFound) {
		s.logger.Error("Failed to get session", "error", err)
		return nil, false, err
	}

	session, err = s.sessionRepo.GetByRetiredTokenHash(tokenHash)
	if err == nil {
		return session, true, nil
	}
	if !errors.Is(err, repositories.ErrNotFound) {
		s.logger.Error("Failed to get session of a retired token", "error", err)
		return nil, false, err
	}
	return nil, false, ErrInvalidSession
}

// refreshSession applies the refresh rules to the session that the token hash belongs to. done is false only when
// a concurrent request changed the session first: the caller reads it again and retries
func (s *Service) refreshSession(session *models.UserSession, tokenHash string, retired bool) (tokens *SessionTokens,
	done bool, err error) {
	now := s.sessionNow()
	if sessionExpired(session, now) {
		s.logger.Debug("Refresh failed - session expired", "session_id", session.ID, "user_id", session.UserID)
		if err := s.sessionRepo.Delete(session.ID); err != nil {
			return nil, true, err
		}
		return nil, true, ErrInvalidSession
	}
	if retired {
		return nil, true, &RefreshTokenReuseError{
			UserID:    session.UserID,
			SessionID: session.ID,
			RevokeErr: s.sessionRepo.Delete(session.ID),
		}
	}

	user, err := s.sessionUser(session)
	if err != nil {
		return nil, true, err
	}

	fromPrevious := tokenHash != session.TokenHash
	if fromPrevious && session.RotatedAt != nil && now.Sub(*session.RotatedAt) <= RefreshGracePeriod {
		accessToken, err := s.jwtService.GenerateToken(user.ID, user.Email)
		if err != nil {
			s.logger.Error("Failed to generate token", "error", err)
			return nil, true, err
		}
		s.logger.Debug("Session refreshed with the previous token within the grace window",
			"session_id", session.ID, "user_id", user.ID)
		return &SessionTokens{User: user, AccessToken: accessToken}, true, nil
	}

	// Both tokens are made before the rotation: once it is stored, the answer should reach the client
	accessToken, err := s.jwtService.GenerateToken(user.ID, user.Email)
	if err != nil {
		s.logger.Error("Failed to generate token", "error", err)
		return nil, true, err
	}
	newToken, newHash, err := newRefreshToken()
	if err != nil {
		s.logger.Error("Failed to generate refresh token", "error", err)
		return nil, true, err
	}

	var rotated bool
	if fromPrevious {
		// The answer of the last rotation may never have arrived: rotate again from the previous token. The
		// replaced current token is retired, so whoever holds it is caught when presenting it
		rotated, err = s.sessionRepo.RotateFromPrevious(session.ID, session.TokenHash, tokenHash, newHash, now,
			MaxRetiredTokensPerSession)
	} else {
		rotated, err = s.sessionRepo.Rotate(session.ID, tokenHash, newHash, now, MaxRetiredTokensPerSession)
	}
	if err != nil {
		return nil, true, err
	}
	if !rotated {
		return nil, false, nil
	}

	// After the rotation the session was used now: the idle window starts again
	session.LastUsedAt = now
	s.logger.Debug("Session refreshed", "session_id", session.ID, "user_id", user.ID, "from_previous", fromPrevious)
	return &SessionTokens{
		User:            user,
		AccessToken:     accessToken,
		RefreshToken:    newToken,
		RefreshTokenTTL: sessionRemaining(session, now),
	}, true, nil
}

// sessionUser returns the active owner of the session. A session of a user who no longer exists or is not
// active is deleted and is an ErrInvalidSession
func (s *Service) sessionUser(session *models.UserSession) (*models.User, error) {
	user, err := s.userRepo.GetByID(session.UserID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.logger.Error("Failed to get user of session", "error", err, "user_id", session.UserID)
		return nil, err
	}
	if err == nil && user.IsActive {
		return user, nil
	}

	s.logger.Debug("Refresh failed - user missing or inactive", "session_id", session.ID, "user_id", session.UserID)
	if err := s.sessionRepo.Delete(session.ID); err != nil {
		return nil, err
	}
	return nil, ErrInvalidSession
}

// startSession creates the session of a successful login. currentRefreshTokens are the refresh cookies the
// browser sent: their sessions are replaced (deleted after the new one is stored, so that a failed login keeps
// them) instead of being left behind. Then the user keeps at most MaxSessionsPerUser sessions, and the expired
// sessions of all users are removed, because no background job exists. The clean-ups are housekeeping and do not
// fail the login
func (s *Service) startSession(user *models.User, currentRefreshTokens []string) (*SessionTokens, error) {
	accessToken, err := s.jwtService.GenerateToken(user.ID, user.Email)
	if err != nil {
		s.logger.Error("Failed to generate token", "error", err)
		return nil, err
	}

	refreshToken, tokenHash, err := newRefreshToken()
	if err != nil {
		s.logger.Error("Failed to generate refresh token", "error", err)
		return nil, err
	}
	now := s.sessionNow()
	session, err := s.sessionRepo.Create(user.ID, tokenHash, now)
	if err != nil {
		return nil, err
	}

	if _, err := s.deleteSessionsOf(currentRefreshTokens); err != nil {
		s.logger.Warn("Failed to delete the replaced session at login", "error", err, "user_id", user.ID)
	}
	if removed, err := s.sessionRepo.DeleteLeastRecentlyUsed(user.ID, MaxSessionsPerUser); err != nil {
		s.logger.Warn("Failed to delete the sessions over the limit", "error", err, "user_id", user.ID)
	} else if removed > 0 {
		s.logger.Info("Sessions over the limit deleted", "user_id", user.ID, "count", removed)
	}
	if removed, err := s.sessionRepo.DeleteExpired(now.Add(-SessionIdleTimeout), now.Add(-SessionAbsoluteTimeout)); err != nil {
		s.logger.Warn("Failed to delete expired sessions", "error", err)
	} else if removed > 0 {
		s.logger.Debug("Expired sessions deleted", "count", removed)
	}

	s.logger.Debug("Session created", "session_id", session.ID, "user_id", user.ID)
	return &SessionTokens{
		User:            user,
		AccessToken:     accessToken,
		RefreshToken:    refreshToken,
		RefreshTokenTTL: sessionRemaining(session, now),
	}, nil
}

// Logout deletes the sessions of the refresh tokens (the refresh cookies of the request): a token may be the
// current, the previous or a retired one of its session. It reports whether a session was deleted; empty or
// unknown tokens are not an error
func (s *Service) Logout(refreshTokens []string) (bool, error) {
	deleted, err := s.deleteSessionsOf(refreshTokens)
	if err != nil {
		return false, err
	}
	s.logger.Debug("Logout", "sessions_deleted", deleted)
	return deleted > 0, nil
}

// deleteSessionsOf deletes the session of every refresh token and returns how many were deleted
func (s *Service) deleteSessionsOf(refreshTokens []string) (int64, error) {
	var deleted int64
	for _, token := range refreshTokens {
		if token == "" {
			continue
		}
		count, err := s.sessionRepo.DeleteByTokenHash(hashRefreshToken(token))
		if err != nil {
			return deleted, err
		}
		deleted += count
	}
	return deleted, nil
}

// RevokeAllSessions ends every session of the user. A password change or reset must call it. Access tokens
// already issued stay valid until they expire (at most auth.AccessTokenTTL)
func (s *Service) RevokeAllSessions(userID int) error {
	deleted, err := s.sessionRepo.DeleteByUserID(userID)
	if err != nil {
		return err
	}
	s.logger.Info("All sessions of user revoked", "user_id", userID, "sessions_deleted", deleted)
	return nil
}

// sessionNow is the current time in the precision of the stored session times (milliseconds), so that the
// remaining lifetime of a new or rotated session is exactly the idle timeout
func (s *Service) sessionNow() time.Time {
	return s.now().Truncate(time.Millisecond)
}

// sessionExpired reports whether the session is past the idle or the absolute timeout. The same bounds as
// UserSessionRepository.DeleteExpired
func sessionExpired(session *models.UserSession, now time.Time) bool {
	return sessionRemaining(session, now) <= 0
}

// sessionRemaining is the time left until the first of the two timeouts
func sessionRemaining(session *models.UserSession, now time.Time) time.Duration {
	end := session.LastUsedAt.Add(SessionIdleTimeout)
	if absoluteEnd := session.CreatedAt.Add(SessionAbsoluteTimeout); absoluteEnd.Before(end) {
		end = absoluteEnd
	}
	return end.Sub(now)
}

// newRefreshToken returns a random refresh token and its hash
func newRefreshToken() (token, tokenHash string, err error) {
	raw := make([]byte, refreshTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	return token, hashRefreshToken(token), nil
}

func hashRefreshToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
