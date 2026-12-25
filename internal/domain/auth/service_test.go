package domain_auth

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"ExpenseTracker-Backend/internal/config"
	domain_user "ExpenseTracker-Backend/internal/domain/user"
	"ExpenseTracker-Backend/internal/utils"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const secret = "test-secret"

type noUsers struct{ Repository }

func (noUsers) GetUserByEmail(context.Context, string) (*domain_user.User, error) {
	return nil, errors.New("user not found")
}

func TestResetGuessesAreCappedPerAccount(t *testing.T) {
	s := NewService(noUsers{}, nil, &config.Config{})
	guess := func(email string) error { return s.ResetPassword(context.Background(), email, "000000", "secret1") }
	for i := range 5 {
		if err := guess("a@b.co"); err != errBadOTP {
			t.Fatalf("guess %d: %v", i+1, err)
		}
	}
	if err := guess("a@b.co"); err != ErrTooManyResets {
		t.Fatalf("sixth guess: %v", err)
	}
	if err := guess("c@d.co"); err != errBadOTP {
		t.Fatalf("another account was capped: %v", err)
	}
}

func TestOldRefreshTokenIsNotAnAccessToken(t *testing.T) {
	old, err := jwt.NewWithClaims(jwt.SigningMethodHS256, &utils.TokenClaims{
		UserID:           1,
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
	}).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := utils.ValidateAccessToken(old, secret); err == nil {
		t.Fatal("accepted")
	}
}

// Needs a migrated, throwaway database: TEST_DB_URL=postgres://... go test ./internal/domain/auth
func TestSessions(t *testing.T) {
	url := os.Getenv("TEST_DB_URL")
	if url == "" {
		t.Skip("TEST_DB_URL not set")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewRepository(db)
	s := NewService(repo, nil, &config.Config{JWTSecret: secret})

	const email, pass = "sessions-test@example.com", "secret1"
	cleanup := func() { db.Exec(ctx, `DELETE FROM users WHERE email = $1`, email) }
	cleanup()
	defer cleanup()
	if err := s.Register(ctx, RegisterUserRequest{Email: email, Name: "T", Password: pass}); err != nil {
		t.Fatal(err)
	}
	login := func(pass string) *LoginUserResponse {
		t.Helper()
		r, err := s.Login(ctx, LoginUserRequest{Email: email, Password: pass})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	refresh := func(tok string) error {
		_, err := s.RefreshToken(ctx, RefreshTokenRequest{RefreshToken: tok})
		return err
	}

	a, b := login(pass), login(pass)
	claims, err := utils.ValidateAccessToken(a.AccessToken, secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := utils.ValidateAccessToken(a.RefreshToken, secret); err == nil {
		t.Fatal("refresh token works as an access token")
	}
	for range 2 { // the app renews from several requests at once
		if err := refresh(a.RefreshToken); err != nil {
			t.Fatal(err)
		}
	}
	if err := refresh("made-up"); err != ErrInvalidSession {
		t.Fatalf("made-up token: %v", err)
	}

	if err := s.Logout(ctx, claims.UserID); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{a.RefreshToken, b.RefreshToken} {
		if err := refresh(tok); err != ErrInvalidSession {
			t.Fatalf("after logout: %v", err)
		}
	}

	c := login(pass)
	db.Exec(ctx, `UPDATE auth_sessions SET expires_at = NOW() - INTERVAL '1 second' WHERE user_id = $1`, claims.UserID)
	if err := refresh(c.RefreshToken); err != ErrInvalidSession {
		t.Fatalf("expired session: %v", err)
	}

	d := login(pass) // also clears the expired row
	var n int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM auth_sessions WHERE user_id = $1`, claims.UserID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d sessions left, %v", n, err)
	}
	for _, code := range []string{"111111", "222222"} {
		h, _ := HashOTP(code)
		if err := repo.CreatePasswordResetOTP(ctx, claims.UserID, h, time.Now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ResetPassword(ctx, email, "111111", "secret2"); err != nil {
		t.Fatal(err)
	}
	if err := refresh(d.RefreshToken); err != ErrInvalidSession {
		t.Fatalf("after reset: %v", err)
	}
	if err := s.ResetPassword(ctx, email, "222222", "secret3"); err != errBadOTP {
		t.Fatalf("a second live code still worked: %v", err)
	}
	login("secret2")
}
