package models

import "time"

// UserSession is one web login: a row that the refresh token of a browser points to.
// Only sha256 hashes of the refresh token are kept, never the token itself
type UserSession struct {
	ID     int
	UserID int
	// TokenHash is the hash of the current refresh token
	TokenHash string
	// PreviousTokenHash is the hash of the token replaced by the last rotation, empty before the first rotation
	PreviousTokenHash string
	// RotatedAt is the time of the last rotation, nil before the first one
	RotatedAt *time.Time
	// CreatedAt is the login time: the absolute timeout counts from it
	CreatedAt time.Time
	// LastUsedAt is the login or the last rotation: the idle timeout counts from it
	LastUsedAt time.Time
}
