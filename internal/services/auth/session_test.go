package auth

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ypeskov/kkal-tracker/internal/auth"
	"ypeskov/kkal-tracker/internal/database"
	"ypeskov/kkal-tracker/internal/models"
	"ypeskov/kkal-tracker/internal/repositories"

	"github.com/pressly/goose/v3"
	"golang.org/x/crypto/bcrypt"
)

const testPassword = "secret-password"

var errStorage = errors.New("disk I/O error")

// testClock is the controllable clock of the service; safe for concurrent refreshes
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type sessionEnv struct {
	t        *testing.T
	db       *sql.DB
	service  *Service
	clock    *testClock
	userRepo repositories.UserRepository
	jwt      *auth.JWTService
}

// newSessionEnv builds the service on a fresh migrated SQLite database with the real repositories
func newSessionEnv(t *testing.T) *sessionEnv {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	path := filepath.Join(t.TempDir(), "app.db")
	goose.SetLogger(goose.NopLogger())
	if err := database.MigrateUp(path, filepath.Join("..", "..", "..", database.MigrationsDir), logger); err != nil {
		t.Fatalf("failed to run migrations: %v", err)
	}
	db, err := database.New(path, logger)
	if err != nil {
		t.Fatalf("failed to open database: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	userRepo := repositories.NewUserRepository(db, logger, repositories.DialectSQLite)
	sessionRepo := repositories.NewUserSessionRepository(db, repositories.DialectSQLite, logger)
	tokenRepo := repositories.NewActivationTokenRepository(db, repositories.DialectSQLite, logger)
	jwtService := auth.NewJWTService(strings.Repeat("s", 32))

	// Nanoseconds on purpose: sessions are stored in milliseconds, and the lifetimes must still be exact
	clock := &testClock{now: time.Date(2026, 12, 4, 10, 0, 0, 123456789, time.UTC)}
	service := New(userRepo, tokenRepo, sessionRepo, jwtService, nil, logger)
	service.now = clock.Now

	return &sessionEnv{t: t, db: db, service: service, clock: clock, userRepo: userRepo, jwt: jwtService}
}

func (e *sessionEnv) createUser(email string, active bool) *models.User {
	e.t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		e.t.Fatal(err)
	}
	user, err := e.userRepo.CreateWithLanguage(email, string(hash), "en_US", active)
	if err != nil {
		e.t.Fatalf("failed to create user: %v", err)
	}
	return user
}

func (e *sessionEnv) login(email string) *SessionTokens {
	e.t.Helper()
	tokens, err := e.service.Login(email, testPassword, nil)
	if err != nil {
		e.t.Fatalf("Login(%s) error = %v", email, err)
	}
	return tokens
}

func (e *sessionEnv) refresh(token string) *SessionTokens {
	e.t.Helper()
	tokens, err := e.service.Refresh([]string{token}, nil)
	if err != nil {
		e.t.Fatalf("Refresh() error = %v", err)
	}
	return tokens
}

func (e *sessionEnv) expectInvalid(token string) error {
	e.t.Helper()
	tokens, err := e.service.Refresh([]string{token}, nil)
	if !errors.Is(err, ErrInvalidSession) {
		e.t.Fatalf("Refresh() = %+v, %v; want ErrInvalidSession", tokens, err)
	}
	return err
}

// sessionRow is a session as stored: token hashes, times in Unix milliseconds
type sessionRow struct {
	ID                int
	UserID            int
	TokenHash         string
	PreviousTokenHash sql.NullString
	RotatedAt         sql.NullInt64
	CreatedAt         int64
	LastUsedAt        int64
}

func (e *sessionEnv) rows() []sessionRow {
	e.t.Helper()
	result, err := e.db.Query(`SELECT id, user_id, token_hash, previous_token_hash, rotated_at, created_at, last_used_at
		FROM user_sessions ORDER BY id`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer result.Close()
	var rows []sessionRow
	for result.Next() {
		var r sessionRow
		if err := result.Scan(&r.ID, &r.UserID, &r.TokenHash, &r.PreviousTokenHash, &r.RotatedAt, &r.CreatedAt,
			&r.LastUsedAt); err != nil {
			e.t.Fatal(err)
		}
		rows = append(rows, r)
	}
	return rows
}

func (e *sessionEnv) onlyRow() sessionRow {
	e.t.Helper()
	rows := e.rows()
	if len(rows) != 1 {
		e.t.Fatalf("sessions = %+v, want exactly one", rows)
	}
	return rows[0]
}

func (e *sessionEnv) expectRows(want int) {
	e.t.Helper()
	if rows := e.rows(); len(rows) != want {
		e.t.Fatalf("sessions = %d (%+v), want %d", len(rows), rows, want)
	}
}

func TestLoginStartsSession(t *testing.T) {
	env := newSessionEnv(t)
	user := env.createUser("a@example.com", true)

	tokens := env.login("a@example.com")

	if tokens.User.ID != user.ID || tokens.RefreshToken == "" || tokens.RefreshTokenTTL != SessionIdleTimeout {
		t.Fatalf("tokens = %+v, want the user, a refresh token and the idle timeout as its lifetime", tokens)
	}
	if len(tokens.RefreshToken) < 43 {
		t.Errorf("refresh token has %d characters, want at least 32 random bytes", len(tokens.RefreshToken))
	}

	row := env.onlyRow()
	if row.UserID != user.ID || row.TokenHash != hashRefreshToken(tokens.RefreshToken) {
		t.Errorf("session = %+v, want the user and the sha256 of the token", row)
	}
	if strings.Contains(row.TokenHash, tokens.RefreshToken) || row.PreviousTokenHash.Valid || row.RotatedAt.Valid {
		t.Errorf("session = %+v, want only the hash and no rotation", row)
	}
	if login := env.clock.Now().UnixMilli(); row.CreatedAt != login || row.LastUsedAt != login {
		t.Errorf("session times = %d / %d, want the login time %d", row.CreatedAt, row.LastUsedAt, login)
	}

	claims, err := env.jwt.ValidateToken(tokens.AccessToken)
	if err != nil {
		t.Fatalf("access token is not valid: %v", err)
	}
	if lifetime := claims.ExpiresAt.Sub(claims.IssuedAt.Time); lifetime != 15*time.Minute {
		t.Errorf("access token lifetime = %v, want 15m", lifetime)
	}
	if claims.UserID != user.ID {
		t.Errorf("access token user = %d, want %d", claims.UserID, user.ID)
	}
}

func TestFailedLoginCreatesNoSession(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("active@example.com", true)
	env.createUser("inactive@example.com", false)

	if _, err := env.service.Login("active@example.com", "wrong", nil); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("wrong password: error = %v, want ErrInvalidCredentials", err)
	}
	if _, err := env.service.Login("nobody@example.com", testPassword, nil); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("unknown user: error = %v, want ErrInvalidCredentials", err)
	}
	if _, err := env.service.Login("inactive@example.com", testPassword, nil); !errors.Is(err, ErrUserNotActivated) {
		t.Errorf("inactive user: error = %v, want ErrUserNotActivated", err)
	}
	env.expectRows(0)
}

func TestTwoLoginsAreIndependentSessions(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)

	first := env.login("a@example.com")
	second := env.login("a@example.com")
	env.expectRows(2)

	env.refresh(first.RefreshToken)
	env.refresh(second.RefreshToken)
	env.expectRows(2)
}

func TestLoginReplacesTheSessionOfTheBrowser(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	old := env.login("a@example.com")

	tokens, err := env.service.Login("a@example.com", testPassword, []string{old.RefreshToken})
	if err != nil {
		t.Fatal(err)
	}

	if row := env.onlyRow(); row.TokenHash != hashRefreshToken(tokens.RefreshToken) {
		t.Errorf("remaining session = %+v, want the new one", row)
	}
	env.expectInvalid(old.RefreshToken)
}

func TestLoginWithUnknownCookieStillSucceeds(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)

	if _, err := env.service.Login("a@example.com", testPassword, []string{"garbage"}); err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	env.expectRows(1)
}

func TestLoginDeletesExpiredSessionsOfAllUsers(t *testing.T) {
	env := newSessionEnv(t)
	other := env.createUser("other@example.com", true)
	env.createUser("b@example.com", true)
	repo := env.service.sessionRepo
	now := env.clock.Now()

	// Idle: last used exactly one idle timeout ago
	if _, err := repo.Create(other.ID, "idle", now.Add(-SessionIdleTimeout)); err != nil {
		t.Fatal(err)
	}
	// Absolute: used an hour ago, but the login was one absolute timeout ago
	old, err := repo.Create(other.ID, "old", now.Add(-SessionAbsoluteTimeout))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Rotate(old.ID, "old", "old-rotated", now.Add(-time.Hour), MaxRetiredTokensPerSession); err != nil {
		t.Fatal(err)
	}
	// Valid: one millisecond inside both windows
	if _, err := repo.Create(other.ID, "fresh", now.Add(-SessionIdleTimeout+time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	env.expectRows(3)

	env.login("b@example.com")

	rows := env.rows()
	if len(rows) != 2 || rows[0].TokenHash != "fresh" {
		t.Fatalf("sessions after the login = %+v, want the valid session of the other user and the new one", rows)
	}
}

func TestRefreshRotatesTheCurrentToken(t *testing.T) {
	env := newSessionEnv(t)
	user := env.createUser("a@example.com", true)
	login := env.login("a@example.com")

	env.clock.Advance(time.Hour)
	tokens := env.refresh(login.RefreshToken)

	if tokens.User.ID != user.ID || tokens.User.Email != user.Email {
		t.Errorf("user = %+v, want %+v", tokens.User, user)
	}
	if tokens.RefreshToken == "" || tokens.RefreshToken == login.RefreshToken {
		t.Fatalf("refresh token = %q, want a new one", tokens.RefreshToken)
	}
	if tokens.RefreshTokenTTL != SessionIdleTimeout {
		t.Errorf("refresh token lifetime = %v, want the idle timeout", tokens.RefreshTokenTTL)
	}
	if _, err := env.jwt.ValidateToken(tokens.AccessToken); err != nil {
		t.Errorf("access token is not valid: %v", err)
	}

	row := env.onlyRow()
	now := env.clock.Now().UnixMilli()
	if row.TokenHash != hashRefreshToken(tokens.RefreshToken) ||
		row.PreviousTokenHash.String != hashRefreshToken(login.RefreshToken) ||
		row.RotatedAt.Int64 != now || row.LastUsedAt != now || row.CreatedAt == now {
		t.Errorf("session after the rotation = %+v", row)
	}

	// The new token is the current one now
	env.clock.Advance(time.Hour)
	env.refresh(tokens.RefreshToken)
}

func TestRefreshWithPreviousTokenWithinGraceWindow(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	login := env.login("a@example.com")
	current := env.refresh(login.RefreshToken)
	before := env.onlyRow()

	env.clock.Advance(RefreshGracePeriod)
	tokens := env.refresh(login.RefreshToken)

	if tokens.RefreshToken != "" || tokens.RefreshTokenTTL != 0 {
		t.Errorf("grace refresh returned refresh token %q / %v, want none", tokens.RefreshToken, tokens.RefreshTokenTTL)
	}
	if claims, err := env.jwt.ValidateToken(tokens.AccessToken); err != nil || claims.UserID != before.UserID {
		t.Errorf("access token = %v, %v; want a valid token of the user", claims, err)
	}
	if after := env.onlyRow(); after != before {
		t.Errorf("session changed in the grace window: %+v, want %+v", after, before)
	}

	// The current token still works afterwards
	env.refresh(current.RefreshToken)
}

// retiredCount is the number of retired token hashes of all sessions
func (e *sessionEnv) retiredCount() int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM user_session_retired_tokens`).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *sessionEnv) isRetired(token string) bool {
	e.t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM user_session_retired_tokens WHERE token_hash = ?`,
		hashRefreshToken(token)).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n == 1
}

func expectReuse(t *testing.T, err error, userID, sessionID int) {
	t.Helper()
	reuse, ok := errors.AsType[*RefreshTokenReuseError](err)
	if !ok || reuse.UserID != userID || reuse.SessionID != sessionID || reuse.RevokeErr != nil {
		t.Errorf("error = %#v, want RefreshTokenReuseError of user %d, session %d", err, userID, sessionID)
	}
}

// The answer of a rotation is lost: the browser keeps the previous token, and its next refresh after the grace
// window rotates the session again instead of ending it
func TestPreviousTokenAfterGraceWindowRotatesAgain(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	login := env.login("a@example.com")
	lost := env.refresh(login.RefreshToken)

	env.clock.Advance(RefreshGracePeriod + time.Millisecond)
	tokens, err := env.service.Refresh([]string{login.RefreshToken}, nil)
	if err != nil {
		t.Fatalf("Refresh() with the previous token after the grace window: error = %v, want a rotation", err)
	}
	if tokens.RefreshToken == "" || tokens.RefreshToken == lost.RefreshToken || tokens.RefreshTokenTTL != SessionIdleTimeout {
		t.Fatalf("tokens = %+v, want a new refresh token with the full idle window", tokens)
	}
	if _, err := env.jwt.ValidateToken(tokens.AccessToken); err != nil {
		t.Errorf("access token is not valid: %v", err)
	}

	row := env.onlyRow()
	now := env.clock.Now().UnixMilli()
	if row.TokenHash != hashRefreshToken(tokens.RefreshToken) ||
		row.PreviousTokenHash.String != hashRefreshToken(login.RefreshToken) ||
		row.RotatedAt.Int64 != now || row.LastUsedAt != now {
		t.Errorf("session = %+v, want the new token as current, the presented one as previous, used now", row)
	}
	if !env.isRetired(lost.RefreshToken) || env.retiredCount() != 1 {
		t.Errorf("retired tokens = %d, want only the replaced current token", env.retiredCount())
	}

	// The session goes on with the new token
	env.clock.Advance(time.Hour)
	env.refresh(tokens.RefreshToken)
}

// A thief refreshes once with a copied token; the victim refreshes after the grace window and rotates again, which
// retires the thief's token: the thief's next refresh is proven reuse and ends the session
func TestThiefWhoRotatedOnceIsCaughtAfterTheVictimRotates(t *testing.T) {
	env := newSessionEnv(t)
	user := env.createUser("a@example.com", true)
	victim := env.login("a@example.com")
	sessionID := env.onlyRow().ID

	thief := env.refresh(victim.RefreshToken)
	env.clock.Advance(time.Minute)
	victimAgain := env.refresh(victim.RefreshToken)

	env.clock.Advance(time.Minute)
	expectReuse(t, env.expectInvalid(thief.RefreshToken), user.ID, sessionID)
	env.expectRows(0)
	if env.retiredCount() != 0 {
		t.Errorf("retired tokens = %d after the revocation, want 0 (cascade)", env.retiredCount())
	}
	env.expectInvalid(victimAgain.RefreshToken)
}

// A thief refreshes twice with a copied token; the victim comes back with the original one, which is retired by
// then: proven reuse, the session (and the thief's access to it) ends
func TestVictimReturningAfterThiefRotatedTwiceRevokesSession(t *testing.T) {
	env := newSessionEnv(t)
	user := env.createUser("a@example.com", true)
	victim := env.login("a@example.com")
	sessionID := env.onlyRow().ID

	second := env.refresh(victim.RefreshToken)
	env.clock.Advance(15 * time.Minute)
	third := env.refresh(second.RefreshToken)
	env.clock.Advance(time.Hour)

	expectReuse(t, env.expectInvalid(victim.RefreshToken), user.ID, sessionID)
	env.expectRows(0)
	env.expectInvalid(third.RefreshToken)
	env.expectInvalid(second.RefreshToken)
}

// Every token that leaves the {current, previous} pair is retired
func TestRotationsRetireEveryReplacedToken(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	tokens := env.login("a@example.com")
	chain := []string{tokens.RefreshToken}
	for range 5 {
		env.clock.Advance(15 * time.Minute)
		tokens = env.refresh(tokens.RefreshToken)
		chain = append(chain, tokens.RefreshToken)
	}

	// The last token is current, the one before is previous, the others are retired
	for i, token := range chain[:len(chain)-2] {
		if !env.isRetired(token) {
			t.Errorf("token %d is not retired", i)
		}
	}
	if env.retiredCount() != len(chain)-2 {
		t.Errorf("retired tokens = %d, want %d", env.retiredCount(), len(chain)-2)
	}
}

func TestRefreshWithoutOrWithUnknownTokenChangesNothing(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	env.login("a@example.com")
	before := env.onlyRow()

	for _, token := range []string{"", "garbage", strings.Repeat("x", 4096)} {
		env.expectInvalid(token)
	}
	if after := env.onlyRow(); after != before {
		t.Errorf("session changed: %+v, want %+v", after, before)
	}
}

func TestRefreshAfterIdleTimeout(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	login := env.login("a@example.com")

	// Just inside the idle window the session is alive and the window starts again
	env.clock.Advance(SessionIdleTimeout - time.Millisecond)
	tokens := env.refresh(login.RefreshToken)

	env.clock.Advance(SessionIdleTimeout)
	env.expectInvalid(tokens.RefreshToken)
	env.expectRows(0)
}

func TestRefreshAfterAbsoluteTimeout(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	tokens := env.login("a@example.com")

	for range 89 {
		env.clock.Advance(24 * time.Hour)
		tokens = env.refresh(tokens.RefreshToken)
	}
	// One day is left: the cookie must not outlive the session
	if tokens.RefreshTokenTTL != 24*time.Hour {
		t.Errorf("refresh token lifetime near the absolute limit = %v, want 24h", tokens.RefreshTokenTTL)
	}
	env.clock.Advance(12 * time.Hour)
	tokens = env.refresh(tokens.RefreshToken)
	if tokens.RefreshTokenTTL != 12*time.Hour {
		t.Errorf("refresh token lifetime = %v, want 12h", tokens.RefreshTokenTTL)
	}

	env.clock.Advance(12 * time.Hour)
	env.expectInvalid(tokens.RefreshToken)
	env.expectRows(0)
}

func TestRefreshOfInactiveOrDeletedUser(t *testing.T) {
	env := newSessionEnv(t)
	inactive := env.createUser("inactive@example.com", true)
	deleted := env.createUser("deleted@example.com", true)
	inactiveTokens := env.login("inactive@example.com")
	deletedTokens := env.login("deleted@example.com")

	if _, err := env.db.Exec(`UPDATE users SET is_active = 0 WHERE id = ?`, inactive.ID); err != nil {
		t.Fatal(err)
	}
	if err := env.userRepo.Delete(deleted.ID); err != nil {
		t.Fatal(err)
	}

	env.expectInvalid(inactiveTokens.RefreshToken)
	env.expectInvalid(deletedTokens.RefreshToken)
	env.expectRows(0)
}

// missingUserRepo answers as if the user of every session were gone (the foreign key normally prevents it)
type missingUserRepo struct {
	repositories.UserRepository
}

func (missingUserRepo) GetByID(int) (*models.User, error) { return nil, sql.ErrNoRows }

func TestRefreshOfSessionWhoseUserIsMissing(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	login := env.login("a@example.com")

	env.service.userRepo = missingUserRepo{env.userRepo}
	env.expectInvalid(login.RefreshToken)
	env.expectRows(0)
}

func TestConcurrentRefreshesRotateOnce(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	login := env.login("a@example.com")

	const requests = 8
	results := make([]*SessionTokens, requests)
	errs := make([]error, requests)
	var start, done sync.WaitGroup
	start.Add(1)
	for i := range requests {
		done.Go(func() {
			start.Wait()
			results[i], errs[i] = env.service.Refresh([]string{login.RefreshToken}, nil)
		})
	}
	start.Done()
	done.Wait()

	var rotated []string
	for i := range requests {
		if errs[i] != nil {
			t.Fatalf("refresh %d: error = %v, want success", i, errs[i])
		}
		if _, err := env.jwt.ValidateToken(results[i].AccessToken); err != nil {
			t.Errorf("refresh %d: access token is not valid: %v", i, err)
		}
		if results[i].RefreshToken != "" {
			rotated = append(rotated, results[i].RefreshToken)
		}
	}
	if len(rotated) != 1 {
		t.Fatalf("rotations = %d, want exactly 1", len(rotated))
	}
	row := env.onlyRow()
	if row.TokenHash != hashRefreshToken(rotated[0]) || row.PreviousTokenHash.String != hashRefreshToken(login.RefreshToken) {
		t.Errorf("session = %+v, want the winning token as current and the login token as previous", row)
	}
}

func TestLogout(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	kept := env.login("a@example.com")
	ended := env.login("a@example.com")

	if _, err := env.service.Logout([]string{ended.RefreshToken}); err != nil {
		t.Fatalf("Logout() error = %v", err)
	}
	env.expectRows(1)
	env.expectInvalid(ended.RefreshToken)
	// The other session of the user keeps working
	env.refresh(kept.RefreshToken)

	// Idempotent: no token, an unknown one, the same one again
	for _, token := range []string{"", "garbage", ended.RefreshToken} {
		if _, err := env.service.Logout([]string{token}); err != nil {
			t.Errorf("Logout(%q) error = %v, want nil", token, err)
		}
	}
	env.expectRows(1)
}

func TestLogoutWithPreviousToken(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	login := env.login("a@example.com")
	current := env.refresh(login.RefreshToken)

	if _, err := env.service.Logout([]string{login.RefreshToken}); err != nil {
		t.Fatal(err)
	}
	env.expectRows(0)
	env.expectInvalid(current.RefreshToken)
}

func TestRevokeAllSessions(t *testing.T) {
	env := newSessionEnv(t)
	user := env.createUser("a@example.com", true)
	env.createUser("b@example.com", true)
	first := env.login("a@example.com")
	second := env.login("a@example.com")
	other := env.login("b@example.com")

	if err := env.service.RevokeAllSessions(user.ID); err != nil {
		t.Fatalf("RevokeAllSessions() error = %v", err)
	}

	env.expectInvalid(first.RefreshToken)
	env.expectInvalid(second.RefreshToken)
	env.refresh(other.RefreshToken)
	env.expectRows(1)
}

func TestRegisterWithoutActivationStartsNoSession(t *testing.T) {
	env := newSessionEnv(t)

	user, err := env.service.Register("cli@example.com", testPassword, "en_US", true)
	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if !user.IsActive {
		t.Error("user created without activation is not active")
	}
	env.expectRows(0)
}

// failingSessionRepo fails the chosen operations of the real repository
type failingSessionRepo struct {
	repositories.UserSessionRepository
	failGet, failGetRetired, failRotate, failDelete, failCreate, failCleanup bool
}

func (r failingSessionRepo) GetByRetiredTokenHash(hash string) (*models.UserSession, error) {
	if r.failGetRetired {
		return nil, errStorage
	}
	return r.UserSessionRepository.GetByRetiredTokenHash(hash)
}

func (r failingSessionRepo) GetByTokenHash(hash string) (*models.UserSession, error) {
	if r.failGet {
		return nil, errStorage
	}
	return r.UserSessionRepository.GetByTokenHash(hash)
}

func (r failingSessionRepo) Rotate(id int, current, next string, now time.Time, keep int) (bool, error) {
	if r.failRotate {
		return false, errStorage
	}
	return r.UserSessionRepository.Rotate(id, current, next, now, keep)
}

func (r failingSessionRepo) RotateFromPrevious(id int, current, previous, next string, now time.Time, keep int) (bool, error) {
	if r.failRotate {
		return false, errStorage
	}
	return r.UserSessionRepository.RotateFromPrevious(id, current, previous, next, now, keep)
}

func (r failingSessionRepo) Delete(id int) error {
	if r.failDelete {
		return errStorage
	}
	return r.UserSessionRepository.Delete(id)
}

func (r failingSessionRepo) DeleteByTokenHash(hash string) (int64, error) {
	if r.failDelete {
		return 0, errStorage
	}
	return r.UserSessionRepository.DeleteByTokenHash(hash)
}

func (r failingSessionRepo) DeleteByUserID(userID int) (int64, error) {
	if r.failDelete {
		return 0, errStorage
	}
	return r.UserSessionRepository.DeleteByUserID(userID)
}

func (r failingSessionRepo) Create(userID int, hash string, now time.Time) (*models.UserSession, error) {
	if r.failCreate {
		return nil, errStorage
	}
	return r.UserSessionRepository.Create(userID, hash, now)
}

func (r failingSessionRepo) DeleteExpired(lastUsed, created time.Time) (int64, error) {
	if r.failCleanup {
		return 0, errStorage
	}
	return r.UserSessionRepository.DeleteExpired(lastUsed, created)
}

func TestStorageFailuresAreNotInvalidSessions(t *testing.T) {
	tests := []struct {
		name    string
		repo    failingSessionRepo
		prepare func(env *sessionEnv, login *SessionTokens) string
	}{
		{"read fails", failingSessionRepo{failGet: true}, nil},
		{"rotation fails", failingSessionRepo{failRotate: true}, nil},
		{"deleting an expired session fails", failingSessionRepo{failDelete: true},
			func(env *sessionEnv, login *SessionTokens) string {
				env.clock.Advance(SessionIdleTimeout)
				return login.RefreshToken
			}},
		{"deleting a reused session fails", failingSessionRepo{failDelete: true},
			func(env *sessionEnv, login *SessionTokens) string {
				env.refresh(env.refresh(login.RefreshToken).RefreshToken)
				return login.RefreshToken
			}},
		{"rotation from the previous token fails", failingSessionRepo{failRotate: true},
			func(env *sessionEnv, login *SessionTokens) string {
				env.refresh(login.RefreshToken)
				env.clock.Advance(time.Minute)
				return login.RefreshToken
			}},
		{"reading retired tokens fails", failingSessionRepo{failGetRetired: true},
			func(*sessionEnv, *SessionTokens) string { return "unknown" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newSessionEnv(t)
			env.createUser("a@example.com", true)
			login := env.login("a@example.com")
			token := login.RefreshToken
			if tt.prepare != nil {
				token = tt.prepare(env, login)
			}

			tt.repo.UserSessionRepository = env.service.sessionRepo
			env.service.sessionRepo = tt.repo
			_, err := env.service.Refresh([]string{token}, nil)
			if !errors.Is(err, errStorage) || errors.Is(err, ErrInvalidSession) {
				t.Errorf("Refresh() error = %v, want the storage error", err)
			}
		})
	}
}

// A reuse whose revocation fails is still reported as a reuse, so that the handler can log the theft signal
func TestReuseIsReportedWhenTheRevocationFails(t *testing.T) {
	env := newSessionEnv(t)
	user := env.createUser("a@example.com", true)
	login := env.login("a@example.com")
	env.refresh(env.refresh(login.RefreshToken).RefreshToken)
	sessionID := env.onlyRow().ID

	env.service.sessionRepo = failingSessionRepo{UserSessionRepository: env.service.sessionRepo, failDelete: true}
	_, err := env.service.Refresh([]string{login.RefreshToken}, nil)

	reuse, ok := errors.AsType[*RefreshTokenReuseError](err)
	if !ok || reuse.UserID != user.ID || reuse.SessionID != sessionID || !errors.Is(reuse.RevokeErr, errStorage) {
		t.Fatalf("error = %#v, want a reuse error of user %d, session %d with the revocation failure", err, user.ID, sessionID)
	}
	if !errors.Is(err, errStorage) || errors.Is(err, ErrInvalidSession) {
		t.Errorf("error = %v, want the storage error and not an invalid session (a 500, not a 401)", err)
	}
	env.expectRows(1)
}

// A login whose new session cannot be stored fails without touching the browser's current session: the handler
// keeps the old cookie on a 500, so that cookie must still refresh
func TestFailedSessionInsertKeepsTheOldSession(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	old := env.login("a@example.com")
	real := env.service.sessionRepo

	env.service.sessionRepo = failingSessionRepo{UserSessionRepository: real, failCreate: true}
	if _, err := env.service.Login("a@example.com", testPassword, []string{old.RefreshToken}); !errors.Is(err, errStorage) {
		t.Fatalf("Login() error = %v, want the storage error", err)
	}

	env.service.sessionRepo = real
	env.expectRows(1)
	env.refresh(old.RefreshToken)
}

func TestLoginStorageFailures(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	real := env.service.sessionRepo

	// Housekeeping failures do not fail the login
	env.service.sessionRepo = failingSessionRepo{UserSessionRepository: real, failDelete: true, failCleanup: true}
	if _, err := env.service.Login("a@example.com", testPassword, []string{"old-cookie"}); err != nil {
		t.Errorf("Login() with failing clean-ups: error = %v, want success", err)
	}

	// Without a stored session there is no login
	env.service.sessionRepo = failingSessionRepo{UserSessionRepository: real, failCreate: true}
	if _, err := env.service.Login("a@example.com", testPassword, nil); !errors.Is(err, errStorage) {
		t.Errorf("Login() with a failing insert: error = %v, want the storage error", err)
	}

	env.service.sessionRepo = failingSessionRepo{UserSessionRepository: real, failDelete: true}
	if _, err := env.service.Logout([]string{"token"}); !errors.Is(err, errStorage) {
		t.Errorf("Logout() error = %v, want the storage error", err)
	}
	if err := env.service.RevokeAllSessions(1); !errors.Is(err, errStorage) {
		t.Errorf("RevokeAllSessions() error = %v, want the storage error", err)
	}
}

// racingSessionRepo lets a competing refresh rotate the token between the read and the update of the first one
type racingSessionRepo struct {
	repositories.UserSessionRepository
	compete func()
}

func (r *racingSessionRepo) Rotate(id int, current, next string, now time.Time, keep int) (bool, error) {
	r.runCompetitor()
	return r.UserSessionRepository.Rotate(id, current, next, now, keep)
}

func (r *racingSessionRepo) RotateFromPrevious(id int, current, previous, next string, now time.Time, keep int) (bool, error) {
	r.runCompetitor()
	return r.UserSessionRepository.RotateFromPrevious(id, current, previous, next, now, keep)
}

func (r *racingSessionRepo) runCompetitor() {
	if compete := r.compete; compete != nil {
		r.compete = nil
		compete()
	}
}

func TestRefreshThatLosesTheRotationRaceUsesTheGraceWindow(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	login := env.login("a@example.com")

	var winner *SessionTokens
	repo := &racingSessionRepo{UserSessionRepository: env.service.sessionRepo}
	repo.compete = func() { winner = env.refresh(login.RefreshToken) }
	env.service.sessionRepo = repo

	loser := env.refresh(login.RefreshToken)

	if winner == nil || winner.RefreshToken == "" {
		t.Fatalf("the competing refresh did not rotate: %+v", winner)
	}
	if loser.RefreshToken != "" || loser.AccessToken == "" {
		t.Errorf("the losing refresh = %+v, want an access token without a new refresh token", loser)
	}
	if row := env.onlyRow(); row.TokenHash != hashRefreshToken(winner.RefreshToken) {
		t.Errorf("session = %+v, want the winner's token as current", row)
	}
}

// Two browsers retry with the previous token after the grace window at the same time (a lost answer seen by two
// tabs): one rotates again, the one that loses the race gets an access token within the grace window
func TestRotationFromPreviousTokenThatLosesTheRaceUsesTheGraceWindow(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	login := env.login("a@example.com")
	env.refresh(login.RefreshToken)
	env.clock.Advance(time.Minute)

	var winner *SessionTokens
	repo := &racingSessionRepo{UserSessionRepository: env.service.sessionRepo}
	repo.compete = func() { winner = env.refresh(login.RefreshToken) }
	env.service.sessionRepo = repo

	loser := env.refresh(login.RefreshToken)

	if winner == nil || winner.RefreshToken == "" {
		t.Fatalf("the competing refresh did not rotate: %+v", winner)
	}
	if loser.RefreshToken != "" || loser.AccessToken == "" {
		t.Errorf("the losing refresh = %+v, want an access token without a new refresh token", loser)
	}
	row := env.onlyRow()
	if row.TokenHash != hashRefreshToken(winner.RefreshToken) || row.PreviousTokenHash.String != hashRefreshToken(login.RefreshToken) {
		t.Errorf("session = %+v, want the winner's token as current and the presented one as previous", row)
	}
}

// The current and the previous token in use at the same time after the grace window are two parties: whichever
// rotates first retires the other one's token, and the other one's refresh revokes the session
func TestCurrentAndPreviousTokenRacingRevokeTheSession(t *testing.T) {
	tests := []struct {
		name string
		// first is the token whose rotation is interrupted, second the one that rotates in between
		first, second func(login, current *SessionTokens) string
	}{
		{"the rotation from the previous token loses",
			func(login, _ *SessionTokens) string { return login.RefreshToken },
			func(_, current *SessionTokens) string { return current.RefreshToken }},
		{"the rotation of the current token loses",
			func(_, current *SessionTokens) string { return current.RefreshToken },
			func(login, _ *SessionTokens) string { return login.RefreshToken }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newSessionEnv(t)
			user := env.createUser("a@example.com", true)
			login := env.login("a@example.com")
			current := env.refresh(login.RefreshToken)
			sessionID := env.onlyRow().ID
			env.clock.Advance(time.Minute)

			var winner *SessionTokens
			repo := &racingSessionRepo{UserSessionRepository: env.service.sessionRepo}
			repo.compete = func() { winner = env.refresh(tt.second(login, current)) }
			env.service.sessionRepo = repo

			_, err := env.service.Refresh([]string{tt.first(login, current)}, nil)

			if winner == nil || winner.RefreshToken == "" {
				t.Fatalf("the competing refresh did not rotate: %+v", winner)
			}
			expectReuse(t, err, user.ID, sessionID)
			env.expectRows(0)
			env.expectInvalid(winner.RefreshToken)
		})
	}
}

// Concurrent refreshes with the previous token after the grace window: all succeed, exactly one rotates
func TestConcurrentRefreshesWithPreviousTokenRotateOnce(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	login := env.login("a@example.com")
	lost := env.refresh(login.RefreshToken)
	env.clock.Advance(time.Minute)

	const requests = 8
	results := make([]*SessionTokens, requests)
	errs := make([]error, requests)
	var start, done sync.WaitGroup
	start.Add(1)
	for i := range requests {
		done.Go(func() {
			start.Wait()
			results[i], errs[i] = env.service.Refresh([]string{login.RefreshToken}, nil)
		})
	}
	start.Done()
	done.Wait()

	var rotated []string
	for i := range requests {
		if errs[i] != nil {
			t.Fatalf("refresh %d: error = %v, want success", i, errs[i])
		}
		if results[i].RefreshToken != "" {
			rotated = append(rotated, results[i].RefreshToken)
		}
	}
	if len(rotated) != 1 {
		t.Fatalf("rotations = %d, want exactly 1", len(rotated))
	}
	row := env.onlyRow()
	if row.TokenHash != hashRefreshToken(rotated[0]) || row.PreviousTokenHash.String != hashRefreshToken(login.RefreshToken) {
		t.Errorf("session = %+v, want the winner as current and the presented token as previous", row)
	}
	if !env.isRetired(lost.RefreshToken) || env.retiredCount() != 1 {
		t.Errorf("retired tokens = %d, want only the replaced current token", env.retiredCount())
	}
}

// The current and the previous token used concurrently by two parties: one of them succeeds, the other revokes
func TestConcurrentCurrentAndPreviousTokenRevokeTheSession(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	login := env.login("a@example.com")
	current := env.refresh(login.RefreshToken)
	env.clock.Advance(time.Minute)

	tokens := []string{login.RefreshToken, current.RefreshToken}
	errs := make([]error, len(tokens))
	var start, done sync.WaitGroup
	start.Add(1)
	for i, token := range tokens {
		done.Go(func() {
			start.Wait()
			_, errs[i] = env.service.Refresh([]string{token}, nil)
		})
	}
	start.Done()
	done.Wait()

	var succeeded, reused int
	for _, err := range errs {
		if err == nil {
			succeeded++
		} else if _, ok := errors.AsType[*RefreshTokenReuseError](err); ok {
			reused++
		}
	}
	if succeeded != 1 || reused != 1 {
		t.Errorf("errors = %v, want one success and one reuse", errs)
	}
	env.expectRows(0)
}

func TestRefreshRateLimitPerSession(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	login := env.login("a@example.com")
	before := env.onlyRow()

	var asked []int
	deny := func(sessionID int) bool {
		asked = append(asked, sessionID)
		return false
	}

	if _, err := env.service.Refresh([]string{login.RefreshToken}, deny); !errors.Is(err, ErrRefreshRateLimited) {
		t.Fatalf("Refresh() error = %v, want ErrRefreshRateLimited", err)
	}
	if len(asked) != 1 || asked[0] != before.ID {
		t.Errorf("limit asked for %v, want the session %d once", asked, before.ID)
	}
	if after := env.onlyRow(); after != before {
		t.Errorf("a limited refresh changed the session: %+v, want %+v", after, before)
	}

	// Unknown tokens never reach the limit; a retired one is revoked whatever the limit says
	asked = nil
	env.expectInvalid("unknown")
	if _, err := env.service.Refresh([]string{"unknown"}, deny); !errors.Is(err, ErrInvalidSession) || len(asked) != 0 {
		t.Errorf("unknown token: error = %v, limit asked %v; want ErrInvalidSession without asking", err, asked)
	}
	env.refresh(env.refresh(login.RefreshToken).RefreshToken)
	if _, err := env.service.Refresh([]string{login.RefreshToken}, deny); !errors.Is(err, ErrInvalidSession) {
		t.Errorf("retired token under the limit: error = %v, want the revocation", err)
	}
	env.expectRows(0)

	// allow true lets the refresh through
	other := env.login("a@example.com")
	if _, err := env.service.Refresh([]string{other.RefreshToken}, func(int) bool { return true }); err != nil {
		t.Errorf("allowed refresh: error = %v", err)
	}
}

func TestRefreshUsesTheFirstCookieThatBelongsToASession(t *testing.T) {
	env := newSessionEnv(t)
	a := env.createUser("a@example.com", true)
	env.createUser("b@example.com", true)
	sessionA := env.login("a@example.com")
	sessionB := env.login("b@example.com")

	// A planted cookie that matches nothing comes first
	tokens, err := env.service.Refresh([]string{"planted", "", sessionA.RefreshToken}, nil)
	if err != nil || tokens.User.ID != a.ID {
		t.Fatalf("Refresh() = %+v, %v; want the session of the matching cookie", tokens, err)
	}

	// Of two valid cookies the first one is used, the other session is untouched
	before := env.rows()[1]
	tokens, err = env.service.Refresh([]string{tokens.RefreshToken, sessionB.RefreshToken}, nil)
	if err != nil || tokens.User.ID != a.ID {
		t.Fatalf("Refresh() = %+v, %v; want the session of the first cookie", tokens, err)
	}
	if after := env.rows()[1]; after != before {
		t.Errorf("the second cookie's session changed: %+v, want %+v", after, before)
	}

	env.expectInvalid("")
	if _, err := env.service.Refresh(nil, nil); !errors.Is(err, ErrInvalidSession) {
		t.Errorf("no cookies: error = %v, want ErrInvalidSession", err)
	}
}

func TestLogoutWithSeveralOrRetiredTokens(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	first := env.login("a@example.com")
	second := env.login("a@example.com")
	kept := env.login("a@example.com")

	ended, err := env.service.Logout([]string{"planted", first.RefreshToken, second.RefreshToken})
	if err != nil || !ended {
		t.Fatalf("Logout() = %v, %v; want both sessions ended", ended, err)
	}
	env.expectRows(1)

	// A retired token ends its session too
	env.refresh(env.refresh(kept.RefreshToken).RefreshToken)
	if ended, err := env.service.Logout([]string{kept.RefreshToken}); err != nil || !ended {
		t.Errorf("Logout() with a retired token = %v, %v; want the session ended", ended, err)
	}
	env.expectRows(0)
	if env.retiredCount() != 0 {
		t.Errorf("retired tokens = %d after the logout, want 0", env.retiredCount())
	}

	if ended, err := env.service.Logout([]string{"unknown"}); err != nil || ended {
		t.Errorf("Logout() with an unknown token = %v, %v; want nothing ended", ended, err)
	}
	if ended, err := env.service.Logout(nil); err != nil || ended {
		t.Errorf("Logout() without cookies = %v, %v; want nothing ended", ended, err)
	}
}

func TestLoginKeepsTheMostRecentlyUsedSessions(t *testing.T) {
	env := newSessionEnv(t)
	user := env.createUser("a@example.com", true)
	env.createUser("b@example.com", true)
	other := env.login("b@example.com")

	sessions := make([]*SessionTokens, MaxSessionsPerUser)
	for i := range sessions {
		sessions[i] = env.login("a@example.com")
		env.clock.Advance(time.Second)
	}
	// The oldest login is the most recently used one now
	sessions[0] = env.refresh(sessions[0].RefreshToken)
	env.clock.Advance(time.Second)

	env.login("a@example.com")

	var n int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM user_sessions WHERE user_id = ?`, user.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != MaxSessionsPerUser {
		t.Errorf("sessions of the user = %d, want %d", n, MaxSessionsPerUser)
	}
	env.expectInvalid(sessions[1].RefreshToken)
	env.refresh(sessions[0].RefreshToken)
	env.refresh(sessions[2].RefreshToken)
	env.refresh(other.RefreshToken)
}

func TestExpiredSessionCleanupDeletesRetiredTokens(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	env.createUser("b@example.com", true)
	tokens := env.login("a@example.com")
	env.refresh(env.refresh(tokens.RefreshToken).RefreshToken)
	if env.retiredCount() != 1 {
		t.Fatalf("retired tokens = %d, want 1", env.retiredCount())
	}

	env.clock.Advance(SessionIdleTimeout)
	env.login("b@example.com")

	env.expectRows(1)
	if env.retiredCount() != 0 {
		t.Errorf("retired tokens = %d after the expired session was deleted, want 0", env.retiredCount())
	}
}

// A planted cookie with a retired token of the session in front of the real cookie: the current token wins, so the
// planted one cannot revoke the session
func TestCurrentTokenWinsOverAPlantedRetiredToken(t *testing.T) {
	env := newSessionEnv(t)
	user := env.createUser("a@example.com", true)
	login := env.login("a@example.com")
	second := env.refresh(login.RefreshToken)
	third := env.refresh(second.RefreshToken)
	sessionID := env.onlyRow().ID
	if !env.isRetired(login.RefreshToken) {
		t.Fatal("the login token is not retired")
	}

	tokens, err := env.service.Refresh([]string{login.RefreshToken, third.RefreshToken}, nil)
	if err != nil || tokens.User.ID != user.ID || tokens.RefreshToken == "" {
		t.Fatalf("Refresh() = %+v, %v; want a rotation with the current token", tokens, err)
	}
	env.expectRows(1)

	// The previous token wins over a retired one too (here: within the grace window)
	tokens, err = env.service.Refresh([]string{login.RefreshToken, third.RefreshToken}, nil)
	if err != nil || tokens.RefreshToken != "" {
		t.Fatalf("Refresh() = %+v, %v; want the grace answer for the previous token", tokens, err)
	}
	env.expectRows(1)

	// With only a retired token the session is revoked, as before
	expectReuse(t, env.expectInvalid(login.RefreshToken), user.ID, sessionID)
}

func TestRotationKeepsOnlyTheNewestRetiredTokens(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	env.createUser("b@example.com", true)
	repo := env.service.sessionRepo
	const keep = 3

	// The other user's session keeps its retired tokens whatever happens to the first one
	other := env.login("b@example.com")
	env.refresh(env.refresh(other.RefreshToken).RefreshToken)

	session, err := repo.Create(1, "t0", env.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	for i := range 8 {
		current, next := fmt.Sprintf("t%d", i), fmt.Sprintf("t%d", i+1)
		if i%2 == 0 {
			if ok, err := repo.Rotate(session.ID, current, next, env.clock.Now(), keep); err != nil || !ok {
				t.Fatalf("rotation %d: %v, %v", i, ok, err)
			}
		} else {
			// A rotation from the previous token (t(i-1) stays previous, t(i) is retired)
			previous := fmt.Sprintf("t%d", i-1)
			if ok, err := repo.RotateFromPrevious(session.ID, current, previous, next, env.clock.Now(), keep); err != nil || !ok {
				t.Fatalf("rotation from the previous token %d: %v, %v", i, ok, err)
			}
		}
	}

	got := dumpRetired(t, env, session.ID)
	if len(got) != keep {
		t.Fatalf("retired tokens of the session = %q, want the newest %d", got, keep)
	}
	// Retirement order: t1, t0, t3, t2, t5, t4, t7 (a rotation retires the previous token, a rotation from the
	// previous token retires the current one); the newest three stay
	if want := []string{"t7", "t4", "t5"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("retired tokens of the session = %q, want %q", got, want)
	}
	if n := len(dumpRetired(t, env, env.rows()[0].ID)); n != 1 {
		t.Errorf("retired tokens of the other session = %d, want 1", n)
	}
}

// dumpRetired returns the retired token hashes of the session, newest first
func dumpRetired(t *testing.T, env *sessionEnv, sessionID int) []string {
	t.Helper()
	rows, err := env.db.Query(`SELECT token_hash FROM user_session_retired_tokens WHERE session_id = ? ORDER BY rowid DESC`,
		sessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var hashes []string
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, hash)
	}
	return hashes
}

// recordingSessionRepo records the retired-token limit the service asks for
type recordingSessionRepo struct {
	repositories.UserSessionRepository
	keep []int
}

func (r *recordingSessionRepo) Rotate(id int, current, next string, now time.Time, keep int) (bool, error) {
	r.keep = append(r.keep, keep)
	return r.UserSessionRepository.Rotate(id, current, next, now, keep)
}

func (r *recordingSessionRepo) RotateFromPrevious(id int, current, previous, next string, now time.Time, keep int) (bool, error) {
	r.keep = append(r.keep, keep)
	return r.UserSessionRepository.RotateFromPrevious(id, current, previous, next, now, keep)
}

func TestRotationsUseTheRetiredTokenLimit(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	login := env.login("a@example.com")
	repo := &recordingSessionRepo{UserSessionRepository: env.service.sessionRepo}
	env.service.sessionRepo = repo

	env.refresh(login.RefreshToken)
	env.clock.Advance(time.Minute)
	env.refresh(login.RefreshToken)

	if len(repo.keep) != 2 || repo.keep[0] != MaxRetiredTokensPerSession || repo.keep[1] != MaxRetiredTokensPerSession {
		t.Errorf("retired-token limits = %v, want %d for both kinds of rotation", repo.keep, MaxRetiredTokensPerSession)
	}
}

// S1: the session disappears between the read and the rotation (a logout or a revocation by another request at the
// same moment). The second pass finds no session: a plain invalid session, no reuse
func TestSessionDeletedBeforeTheRotationIsAnInvalidSession(t *testing.T) {
	env := newSessionEnv(t)
	env.createUser("a@example.com", true)
	login := env.login("a@example.com")

	repo := &racingSessionRepo{UserSessionRepository: env.service.sessionRepo}
	repo.compete = func() {
		if _, err := env.service.Logout([]string{login.RefreshToken}); err != nil {
			t.Fatal(err)
		}
	}
	env.service.sessionRepo = repo

	err := env.expectInvalid(login.RefreshToken)
	if _, ok := errors.AsType[*RefreshTokenReuseError](err); ok {
		t.Errorf("error = %v, want a plain invalid session", err)
	}
	env.expectRows(0)
}

// S1: the second read after a lost race fails in storage: the error is returned (a 500 that keeps the cookie)
func TestSecondReadAfterALostRaceFails(t *testing.T) {
	for _, failing := range []failingSessionRepo{{failGet: true}, {failGetRetired: true}} {
		env := newSessionEnv(t)
		env.createUser("a@example.com", true)
		login := env.login("a@example.com")
		real := env.service.sessionRepo

		repo := &racingSessionRepo{UserSessionRepository: real}
		repo.compete = func() {
			// Another request ends the session, then the storage fails for the second read
			if _, err := env.service.Logout([]string{login.RefreshToken}); err != nil {
				t.Fatal(err)
			}
			failing.UserSessionRepository = real
			env.service.sessionRepo = failing
		}
		env.service.sessionRepo = repo

		_, err := env.service.Refresh([]string{login.RefreshToken}, nil)
		if !errors.Is(err, errStorage) || errors.Is(err, ErrInvalidSession) {
			t.Errorf("failing %+v: error = %v, want the storage error", failing, err)
		}
	}
}

// failingUserRepo fails reading a user
type failingUserRepo struct {
	repositories.UserRepository
}

func (failingUserRepo) GetByID(int) (*models.User, error) { return nil, errStorage }

// S2: storage failures while checking the owner of the session are errors, never an invalid session, and the
// session stays
func TestSessionUserStorageFailures(t *testing.T) {
	t.Run("reading the user fails", func(t *testing.T) {
		env := newSessionEnv(t)
		env.createUser("a@example.com", true)
		login := env.login("a@example.com")
		before := env.onlyRow()

		env.service.userRepo = failingUserRepo{env.userRepo}
		_, err := env.service.Refresh([]string{login.RefreshToken}, nil)

		if !errors.Is(err, errStorage) || errors.Is(err, ErrInvalidSession) {
			t.Errorf("error = %v, want the storage error", err)
		}
		if after := env.onlyRow(); after != before {
			t.Errorf("session changed: %+v, want %+v", after, before)
		}
	})

	t.Run("deleting the session of an inactive user fails", func(t *testing.T) {
		env := newSessionEnv(t)
		user := env.createUser("a@example.com", true)
		login := env.login("a@example.com")
		if _, err := env.db.Exec(`UPDATE users SET is_active = 0 WHERE id = ?`, user.ID); err != nil {
			t.Fatal(err)
		}

		env.service.sessionRepo = failingSessionRepo{UserSessionRepository: env.service.sessionRepo, failDelete: true}
		_, err := env.service.Refresh([]string{login.RefreshToken}, nil)

		if !errors.Is(err, errStorage) || errors.Is(err, ErrInvalidSession) {
			t.Errorf("error = %v, want the storage error", err)
		}
		env.expectRows(1)
	})
}
