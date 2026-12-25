package domain_auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"time"

	"ExpenseTracker-Backend/internal/config"
	domain_user "ExpenseTracker-Backend/internal/domain/user"
	"ExpenseTracker-Backend/internal/middleware"
	"ExpenseTracker-Backend/internal/utils"

	"golang.org/x/time/rate"
)

// sessionTTL is how long a session lasts without being used.
const sessionTTL = 7 * 24 * time.Hour

type Service interface {
	Register(ctx context.Context, req RegisterUserRequest) error
	Login(ctx context.Context, req LoginUserRequest) (*LoginUserResponse, error)
	RefreshToken(ctx context.Context, req RefreshTokenRequest) (*LoginUserResponse, error)
	Logout(ctx context.Context, userID int64) error
	VerifyEmail(ctx context.Context, token string) error
	ForgotPassword(ctx context.Context, email string) error
	ResetPassword(ctx context.Context, email, otp, newPassword string) error
}

type service struct {
	repo        Repository
	emailSender *EmailSender
	config      *config.Config

	// Per account, whatever the IP: a 6-digit code must not be guessable from many addresses.
	resetCodes, resetGuesses *middleware.KeyedLimiter
}

func NewService(repo Repository, emailSender *EmailSender, cfg *config.Config) Service {
	return &service{
		repo:        repo,
		emailSender: emailSender,
		config:      cfg,

		// Five at once, then one every 15 minutes.
		resetCodes:   middleware.NewKeyedLimiter(rate.Every(15*time.Minute), 5),
		resetGuesses: middleware.NewKeyedLimiter(rate.Every(15*time.Minute), 5),
	}
}

func (s *service) Register(ctx context.Context, req RegisterUserRequest) error {
	hashedPassword, err := HashPassword(req.Password)
	if err != nil {
		return err
	}

	user := &domain_user.User{
		Email:        req.Email,
		Name:         req.Name,
		PasswordHash: hashedPassword,
	}

	err = s.repo.CreateUser(ctx, user)
	if err != nil {
		return err
	}

	// Generate email verification token 
	// token, _, err := utils.GenerateAccessToken(user.ID, s.config.JWTSecret)
	// if err == nil {
		// _ = s.emailSender.SendVerificationEmail(user.Email, token)
	// }

	return nil
}

func (s *service) Login(ctx context.Context, req LoginUserRequest) (*LoginUserResponse, error) {
	user, err := s.repo.GetUserByEmail(ctx, req.Email)
	if err != nil {
		if err.Error() == "user not found" {
			return nil, errors.New("invalid email or password")
		}
		log.Printf("DB error in GetUserByEmail: %v", err)
		return nil, err
	}

	if !CheckPasswordHash(req.Password, user.PasswordHash) {
		return nil, errors.New("invalid email or password")
	}

	refreshToken := rand.Text()
	if err := s.repo.CreateSession(ctx, user.ID, hashToken(refreshToken), time.Now().Add(sessionTTL)); err != nil {
		return nil, err
	}
	return s.tokens(user.ID, refreshToken)
}

// RefreshToken returns a new access token and keeps the session alive for another sessionTTL. The
// refresh token itself stays the same: the app renews from several requests at once, and a response
// lost on a bad connection must not sign the user out.
func (s *service) RefreshToken(ctx context.Context, req RefreshTokenRequest) (*LoginUserResponse, error) {
	userID, err := s.repo.ExtendSession(ctx, hashToken(req.RefreshToken), time.Now().Add(sessionTTL))
	if err != nil {
		return nil, err
	}
	return s.tokens(userID, req.RefreshToken)
}

func (s *service) tokens(userID int64, refreshToken string) (*LoginUserResponse, error) {
	accessToken, expiresAt, err := utils.GenerateAccessToken(userID, s.config.JWTSecret)
	if err != nil {
		return nil, err
	}
	return &LoginUserResponse{AccessToken: accessToken, RefreshToken: refreshToken, ExpiresAt: expiresAt}, nil
}

// hashToken is how refresh tokens are stored. They are 128 random bits, so a fast hash is enough,
// and unlike bcrypt it can be looked up.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Logout ends every session of the user, on all devices.
func (s *service) Logout(ctx context.Context, userID int64) error {
	return s.repo.DeleteSession(ctx, userID)
}

func (s *service) VerifyEmail(ctx context.Context, token string) error {
	claims, err := utils.ValidateAccessToken(token, s.config.JWTSecret)
	if err != nil {
		return errors.New("invalid or expired token")
	}

	return s.repo.UpdateUserEmailVerified(ctx, claims.UserID)
}

func (s *service) ForgotPassword(ctx context.Context, email string) error {
	if !s.resetCodes.Allow(email) {
		return ErrTooManyResets
	}
	user, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil {
		return nil
	}

	otp, err := GenerateNumericOTP(6)
	if err != nil {
		return err
	}

	otpHash, _ := HashOTP(otp)
	expiresAt := time.Now().Add(15 * time.Minute)

	err = s.repo.CreatePasswordResetOTP(ctx, user.ID, otpHash, expiresAt)
	if err != nil {
		return err
	}

	err = s.emailSender.SendPasswordResetEmail(user.Email, otp)
	if err != nil {
		log.Printf("ForgotPassword: failed to send email to %s: %v", user.Email, err)
	}
	return nil
}

var (
	errBadOTP        = errors.New("invalid or expired otp")
	ErrTooManyResets = errors.New("too many attempts, please try again in 15 minutes")
)

func (s *service) ResetPassword(ctx context.Context, email, otp, newPassword string) error {
	// Checked before the lookup, so it says nothing about whether the account exists.
	if !s.resetGuesses.Allow(email) {
		return ErrTooManyResets
	}
	user, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil {
		return errBadOTP
	}
	codes, err := s.repo.GetActiveResetOTPs(ctx, user.ID)
	if err != nil {
		return err
	}
	for _, c := range codes {
		if !CheckOTPHash(otp, c.Hash) {
			continue
		}
		hash, err := HashPassword(newPassword)
		if err != nil {
			return err
		}
		return s.repo.ResetPassword(ctx, user.ID, hash)
	}
	return errBadOTP
}