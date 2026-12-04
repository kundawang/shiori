package model

import "time"

// LoginAttempt tracks the number of failed password login attempts for a
// given (username, source IP) combination. It is persisted in the shared
// database so every Shiori instance enforces the same rate limit.
type LoginAttempt struct {
	// Username is the account name used in the login request. The same
	// counter is used for unknown accounts, so their external response stays
	// identical to the one of existing accounts.
	Username string `db:"username"`
	// IP is the source address of the request as reported by GetUserRealIP.
	IP string `db:"ip"`
	// Failures is the number of consecutive failed attempts inside the
	// current window.
	Failures int `db:"failures"`
	// LastFailedAt is the time of the most recent failed attempt.
	LastFailedAt time.Time `db:"last_failed_at"`
}

// DBLoginAttemptsOptions carries the parameters for recording a failed login.
type DBLoginAttemptsOptions struct {
	Username string
	IP       string
	// Window is the period after which a stale counter restarts at one.
	Window time.Duration
	Now    time.Time
}
