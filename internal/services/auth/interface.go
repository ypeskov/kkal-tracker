package auth

import "ypeskov/kkal-tracker/internal/models"

// Servicer defines the auth service contract used by handlers.
type Servicer interface {
	// Login checks the credentials and starts a session; currentRefreshTokens are the refresh cookies of the
	// browser, whose sessions the new one replaces
	Login(email, password string, currentRefreshTokens []string) (*SessionTokens, error)
	// Refresh uses the first of the refresh cookies that belongs to a session; allow is the per-session rate limit
	Refresh(refreshTokens []string, allow func(sessionID int) bool) (*SessionTokens, error)
	// Logout deletes the sessions of the refresh cookies and reports whether one was deleted
	Logout(refreshTokens []string) (bool, error)
	Register(email, password, languageCode string, skipActivation bool) (*models.User, error)
	GetCurrentUser(userID int) (*models.User, error)
	ActivateUser(token string) error
}
