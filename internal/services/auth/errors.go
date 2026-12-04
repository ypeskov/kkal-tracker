package auth

import "errors"

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrUserNotFound       = errors.New("user not found")
	ErrUserNotActivated   = errors.New("user not activated")
	ErrUserAlreadyExists  = errors.New("user already exists")
	ErrInvalidToken       = errors.New("invalid or expired activation token")
	ErrEmailSendFailed    = errors.New("failed to send activation email")
	// ErrInvalidSession is every refresh that does not lead to a token: no or an unknown refresh token, an expired
	// session, a missing or inactive user, reuse of a retired token (see RefreshTokenReuseError)
	ErrInvalidSession = errors.New("invalid session")
	// ErrRefreshRateLimited is a refresh of a valid session over its rate limit; nothing was changed
	ErrRefreshRateLimited = errors.New("refresh rate limit exceeded")
)
