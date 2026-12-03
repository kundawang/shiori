package auth

import (
	"sync"
	"time"
)

// loginAttemptKey identifies a login identity as the combination of the
// account username and the source the attempts come from.
type loginAttemptKey struct {
	username string
	source   string
}

// loginAttemptState holds the failure tracking state for a single identity.
type loginAttemptState struct {
	failures    int
	lockedUntil time.Time
}

// LoginRateLimiter tracks failed password login attempts per
// (username, source) combination and enforces a short cooldown once a
// configurable number of consecutive failures is reached. It is safe for
// concurrent use: each allowed attempt atomically consumes one of the
// available failure slots, so concurrent requests cannot exceed the
// configured threshold.
//
// The limiter only observes password login attempts; API token
// verification and existing sessions are not affected by it.
type LoginRateLimiter struct {
	mu          sync.Mutex
	maxFailures int
	cooldown    time.Duration
	now         func() time.Time
	attempts    map[loginAttemptKey]*loginAttemptState
}

// NewLoginRateLimiter creates a limiter that locks an identity out for
// cooldown after maxFailures consecutive failed login attempts. A
// maxFailures or cooldown of zero (or less) disables the limiter.
func NewLoginRateLimiter(maxFailures int, cooldown time.Duration) *LoginRateLimiter {
	return &LoginRateLimiter{
		maxFailures: maxFailures,
		cooldown:    cooldown,
		now:         time.Now,
		attempts:    make(map[loginAttemptKey]*loginAttemptState),
	}
}

// SetClock overrides the clock used by the limiter. Intended for tests.
func (l *LoginRateLimiter) SetClock(now func() time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = now
}

// Enabled reports whether the limiter enforces anything at all.
func (l *LoginRateLimiter) Enabled() bool {
	return l.maxFailures > 0 && l.cooldown > 0
}

// Allow reports whether a password login attempt for the given
// username/source combination may proceed. Every allowed attempt
// atomically consumes one failure slot before the credentials are
// checked; once maxFailures attempts have been consumed without an
// intervening success, further attempts are rejected until the cooldown
// elapses. A successful login must be reported via RecordSuccess, which
// resets the counter for that identity only.
func (l *LoginRateLimiter) Allow(username, source string) bool {
	if !l.Enabled() {
		return true
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	key := loginAttemptKey{username: username, source: source}
	now := l.now()

	state, ok := l.attempts[key]
	if ok && !state.lockedUntil.IsZero() {
		if now.Before(state.lockedUntil) {
			return false
		}
		// The cooldown elapsed: start a fresh window for this identity.
		delete(l.attempts, key)
		state = nil
		ok = false
	}

	if !ok {
		state = &loginAttemptState{}
		l.attempts[key] = state
	}

	state.failures++
	if state.failures >= l.maxFailures {
		state.lockedUntil = now.Add(l.cooldown)
	}

	return true
}

// RecordSuccess resets the failure counter for the given username/source
// combination after a successful login. Counters of other identities,
// including the same username from other sources, are left untouched.
func (l *LoginRateLimiter) RecordSuccess(username, source string) {
	if !l.Enabled() {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, loginAttemptKey{username: username, source: source})
}

// Failures returns the current consecutive failure count for the given
// username/source combination.
func (l *LoginRateLimiter) Failures(username, source string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	state, ok := l.attempts[loginAttemptKey{username: username, source: source}]
	if !ok {
		return 0
	}
	return state.failures
}

// Locked reports whether the given username/source combination is
// currently in cooldown.
func (l *LoginRateLimiter) Locked(username, source string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	state, ok := l.attempts[loginAttemptKey{username: username, source: source}]
	if !ok || state.lockedUntil.IsZero() {
		return false
	}
	return l.now().Before(state.lockedUntil)
}
