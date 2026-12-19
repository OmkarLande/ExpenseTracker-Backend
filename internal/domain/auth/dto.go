package domain_auth

import (
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Phone keyboards capitalise the first letter and add a trailing space after an autofill
// suggestion, so emails are trimmed and lowercased before they are checked or looked up.
func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

var emailRegex = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]{2,}$`)

func validatePassword(p string) error {
	if utf8.RuneCountInString(p) < 6 {
		return errors.New("password must be at least 6 characters")
	}
	if len(p) > 72 { // bcrypt refuses longer input
		return errors.New("password must be at most 72 characters")
	}
	return nil
}

// Request
type RegisterUserRequest struct {
	Email    string `json:"email"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

func (r *RegisterUserRequest) Validate() error {
	r.Email = normalizeEmail(r.Email)
	r.Name = strings.TrimSpace(r.Name)
	if r.Email == "" || r.Name == "" || r.Password == "" {
		return errors.New("missing required fields")
	}
	if !emailRegex.MatchString(r.Email) {
		return errors.New("invalid email format")
	}
	return validatePassword(r.Password)
}

type LoginUserRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (r *LoginUserRequest) Validate() error {
	r.Email = normalizeEmail(r.Email)
	if r.Email == "" || r.Password == "" {
		return errors.New("missing required fields")
	}
	return nil
}

type VerifyEmailRequest struct {
	Token string `json:"token"`
}

type ForgotPasswordRequest struct {
	Email string `json:"email"`
}

type ResetPasswordRequest struct {
	Email       string `json:"email"`
	OTP         string `json:"otp"`
	NewPassword string `json:"new_password"`
}

func (r *ResetPasswordRequest) Validate() error {
	r.Email = normalizeEmail(r.Email)
	r.OTP = strings.TrimSpace(r.OTP)
	if r.Email == "" || r.OTP == "" || r.NewPassword == "" {
		return errors.New("missing required fields")
	}
	return validatePassword(r.NewPassword)
}

// Response
type LoginUserResponse struct {
    AccessToken  string    `json:"access_token"`
    RefreshToken string    `json:"refresh_token"`
    ExpiresAt    time.Time `json:"expires_at"`
}

type RefreshTokenRequest struct {
	RefreshToken string `json:"refresh_token"`
}

func (r *RefreshTokenRequest) Validate() error {
    if r.RefreshToken == "" {
        return errors.New("refresh token is required")
    }
    return nil
}
