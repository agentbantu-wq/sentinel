// Package auth handles local password authentication and session tokens.
//
// M1 ships local auth: bcrypt passwords and random bearer tokens stored
// hashed in the database. OIDC/SAML SSO is Milestone 5 — the
// Authenticator interface is the seam it will plug into. Passwords are
// never logged and never returned by the API.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// ErrInvalidCredentials is returned when the email/password pair is wrong.
// It is intentionally vague: it does not say which half failed.
var ErrInvalidCredentials = errors.New("invalid email or password")

// HashPassword hashes a password with bcrypt (cost 12).
func HashPassword(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return "", err
	}
	return string(h), nil
}

// CheckPassword verifies a password against a bcrypt hash.
func CheckPassword(hash, password string) error {
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		return ErrInvalidCredentials
	}
	return nil
}

// NewToken returns a random 256-bit bearer token and its SHA-256 hash.
// Only the hash is stored; the token itself is shown to the caller once.
func NewToken() (token, hash string, err error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", "", err
	}
	token = hex.EncodeToString(b[:])
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:]), nil
}

// HashToken returns the SHA-256 hex of a bearer token, for lookup.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// SessionLifetime is how long a login token lasts.
const SessionLifetime = 24 * time.Hour
