package domain_auth

import (
	"context"
	"errors"
	"time"

	domain_user "ExpenseTracker-Backend/internal/domain/user"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	GetUserByEmail(ctx context.Context, email string) (*domain_user.User, error)
	CreateUser(ctx context.Context, user *domain_user.User) error
	UpdateUserEmailVerified(ctx context.Context, userID int64) error
	ResetPassword(ctx context.Context, userID int64, passwordHash string) error

	CreateSession(ctx context.Context, userID int64, refreshTokenHash string, expiresAt time.Time) error
	ExtendSession(ctx context.Context, refreshTokenHash string, expiresAt time.Time) (int64, error)
	DeleteSession(ctx context.Context, userID int64) error

	CreatePasswordResetOTP(ctx context.Context, userID int64, otpHash string, expiresAt time.Time) error
	GetActiveResetOTPs(ctx context.Context, userID int64) ([]ResetOTP, error)
}

var (
	ErrEmailTaken     = errors.New("an account with this email already exists")
	ErrInvalidSession = errors.New("invalid refresh token")
)

type ResetOTP struct {
	ID   int64
	Hash string
}

type postgresRepository struct {
	db *pgxpool.Pool
}

func NewRepository(db *pgxpool.Pool) Repository {
	return &postgresRepository{db: db}
}

func (r *postgresRepository) GetUserByEmail(ctx context.Context, email string) (*domain_user.User, error) {
	query := `SELECT id, email, password_hash, name, photo_url, photo_key, photo_size, bio, is_email_verified, is_transactions_enabled, is_reporting_enabled, is_notification_enabled, created_at, updated_at FROM users WHERE lower(email) = lower($1)`
	var user domain_user.User
	err := r.db.QueryRow(ctx, query, email).Scan(
		&user.ID, &user.Email, &user.PasswordHash, &user.Name, &user.PhotoURL, &user.PhotoKey, &user.PhotoSize, &user.Bio, &user.IsEmailVerified, &user.IsTransactionsEnabled, &user.IsReportingEnabled, &user.IsNotificationEnabled, &user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errors.New("user not found")
		}
		return nil, err
	}
	return &user, nil
}

func (r *postgresRepository) CreateUser(ctx context.Context, user *domain_user.User) error {
	query := `INSERT INTO users (email, password_hash, name) VALUES ($1, $2, $3) RETURNING id, created_at, updated_at`
	err := r.db.QueryRow(ctx, query, user.Email, user.PasswordHash, user.Name).Scan(&user.ID, &user.CreatedAt, &user.UpdatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrEmailTaken
	}
	return err
}

func (r *postgresRepository) UpdateUserEmailVerified(ctx context.Context, userID int64) error {
	query := `UPDATE users SET is_email_verified = TRUE, updated_at = NOW() WHERE id = $1`
	_, err := r.db.Exec(ctx, query, userID)
	return err
}

// ResetPassword sets the password, signs out every device and voids the user's other codes, all or nothing.
func (r *postgresRepository) ResetPassword(ctx context.Context, userID int64, passwordHash string) error {
	query := `WITH sessions AS (DELETE FROM auth_sessions WHERE user_id = $2),
		otps AS (UPDATE password_reset_otps SET used = TRUE WHERE user_id = $2)
		UPDATE users SET password_hash = $1, updated_at = NOW() WHERE id = $2`
	_, err := r.db.Exec(ctx, query, passwordHash, userID)
	return err
}

func (r *postgresRepository) CreateSession(ctx context.Context, userID int64, refreshTokenHash string, expiresAt time.Time) error {
	// Expired rows are cleared here, so the table stays small without a cleanup job.
	query := `WITH expired AS (DELETE FROM auth_sessions WHERE expires_at < NOW())
		INSERT INTO auth_sessions (user_id, refresh_token_hash, expires_at) VALUES ($1, $2, $3)`
	_, err := r.db.Exec(ctx, query, userID, refreshTokenHash, expiresAt)
	return err
}

// ExtendSession moves a live session's expiry and returns its user, or ErrInvalidSession.
func (r *postgresRepository) ExtendSession(ctx context.Context, refreshTokenHash string, expiresAt time.Time) (int64, error) {
	query := `UPDATE auth_sessions SET expires_at = $2 WHERE refresh_token_hash = $1 AND expires_at > NOW() RETURNING user_id`
	var userID int64
	err := r.db.QueryRow(ctx, query, refreshTokenHash, expiresAt).Scan(&userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrInvalidSession
		}
		return 0, err
	}
	return userID, nil
}

func (r *postgresRepository) DeleteSession(ctx context.Context, userID int64) error {
	query := `DELETE FROM auth_sessions WHERE user_id = $1`
	_, err := r.db.Exec(ctx, query, userID)
	return err
}

func (r *postgresRepository) CreatePasswordResetOTP(ctx context.Context, userID int64, otpHash string, expiresAt time.Time) error {
	query := `INSERT INTO password_reset_otps (user_id, otp_hash, expires_at) VALUES ($1, $2, $3)`
	_, err := r.db.Exec(ctx, query, userID, otpHash, expiresAt)
	return err
}

// bcrypt hashes are salted, so an OTP can't be looked up by its hash: fetch the user's live
// codes and compare each one.
func (r *postgresRepository) GetActiveResetOTPs(ctx context.Context, userID int64) ([]ResetOTP, error) {
	query := `SELECT id, otp_hash FROM password_reset_otps WHERE user_id = $1 AND expires_at > NOW() AND used = FALSE ORDER BY id DESC LIMIT 5`
	rows, err := r.db.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ResetOTP, error) {
		var o ResetOTP
		err := row.Scan(&o.ID, &o.Hash)
		return o, err
	})
}
