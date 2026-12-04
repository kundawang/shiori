package domains

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-shiori/shiori/internal/dependencies"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

type AuthDomain struct {
	deps *dependencies.Dependencies
	// now returns the current time. It is a field so tests can freeze the
	// clock and deterministically exercise windows and cooldowns.
	now func() time.Time
}

// IsLoginBlocked reports whether password logins for the (username, ip)
// identity are currently rejected. A counter whose most recent failure is
// older than the configured window has expired and is cleared, allowing a
// fresh set of attempts. When rate limiting is disabled it always returns
// false.
func (d *AuthDomain) IsLoginBlocked(ctx context.Context, username, ip string, now time.Time) (bool, error) {
	cfg := d.deps.Config().Http
	if !cfg.LoginRateLimitEnabled {
		return false, nil
	}

	attempt, err := d.deps.Database().GetLoginAttempt(ctx, username, ip)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return false, nil
		}
		return false, err
	}

	// The whole counter has aged out: drop it and start from scratch.
	if now.Sub(attempt.LastFailedAt) >= cfg.LoginRateLimitWindow {
		if err := d.deps.Database().ResetLoginAttempts(ctx, username, ip); err != nil {
			return false, err
		}
		return false, nil
	}

	if attempt.Failures < cfg.LoginRateLimitMaxTries {
		return false, nil
	}

	// Threshold reached: stay blocked until the cooldown elapses.
	return now.Sub(attempt.LastFailedAt) < cfg.LoginRateLimitCooldown, nil
}

// RecordLoginFailure atomically increments the failed login counter for the
// identity and returns the updated record. The increment is performed in the
// shared database, so concurrent requests handled by different instances
// cannot bypass the threshold.
func (d *AuthDomain) RecordLoginFailure(ctx context.Context, username, ip string, now time.Time) (*model.LoginAttempt, error) {
	cfg := d.deps.Config().Http
	if !cfg.LoginRateLimitEnabled {
		return &model.LoginAttempt{Username: username, IP: ip, Failures: 1, LastFailedAt: now}, nil
	}

	return d.deps.Database().RecordLoginFailure(ctx, model.DBLoginAttemptsOptions{
		Username: username,
		IP:       ip,
		Window:   cfg.LoginRateLimitWindow,
		Now:      now,
	})
}

// ResetLoginAttempts clears the failures for the given identity only.
func (d *AuthDomain) ResetLoginAttempts(ctx context.Context, username, ip string) error {
	if !d.deps.Config().Http.LoginRateLimitEnabled {
		return nil
	}
	return d.deps.Database().ResetLoginAttempts(ctx, username, ip)
}

// Now returns the time used by the domain. It defaults to time.Now and can be
// overridden in tests to freeze the clock.
func (d *AuthDomain) Now() time.Time {
	return d.now()
}

// SetNow overrides the clock used by the domain. It is intended for tests.
func (d *AuthDomain) SetNow(now func() time.Time) {
	d.now = now
}

type JWTClaim struct {
	jwt.RegisteredClaims

	Account *model.AccountDTO
}

func (d *AuthDomain) CheckToken(ctx context.Context, userJWT string) (*model.AccountDTO, error) {
	token, err := jwt.ParseWithClaims(userJWT, &JWTClaim{}, func(token *jwt.Token) (interface{}, error) {
		// Validate algorithm
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}

		return d.deps.Config().Http.SecretKey, nil
	})
	if err != nil {
		return nil, fmt.Errorf("error parsing token: %w", err)
	}

	if claims, ok := token.Claims.(*JWTClaim); ok && token.Valid {
		if claims.Account.ID > 0 {
			return claims.Account, nil
		}

		return claims.Account, nil
	}
	return nil, fmt.Errorf("error obtaining user from JWT claims")
}

func (d *AuthDomain) GetAccountFromCredentials(ctx context.Context, username, password string) (*model.AccountDTO, error) {
	accounts, err := d.deps.Database().ListAccounts(ctx, model.DBListAccountsOptions{
		Username:     username,
		WithPassword: true,
	})
	if err != nil {
		return nil, fmt.Errorf("username or password do not match")
	}

	if len(accounts) != 1 {
		return nil, fmt.Errorf("username or password do not match")
	}

	account := accounts[0]

	if err := bcrypt.CompareHashAndPassword([]byte(account.Password), []byte(password)); err != nil {
		return nil, fmt.Errorf("username or password do not match")
	}

	return model.Ptr(account.ToDTO()), nil
}

func (d *AuthDomain) CreateTokenForAccount(account *model.AccountDTO, expiration time.Time) (string, error) {
	if account == nil {
		return "", fmt.Errorf("account is nil")
	}

	claims := jwt.MapClaims{
		"account": account,
		"exp":     expiration.UTC().Unix(),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)

	t, err := token.SignedString(d.deps.Config().Http.SecretKey)
	if err != nil {
		d.deps.Logger().WithError(err).Error("error signing token")
	}

	return t, err
}

func NewAuthDomain(deps *dependencies.Dependencies) *AuthDomain {
	return &AuthDomain{
		deps: deps,
		now:  time.Now,
	}
}
