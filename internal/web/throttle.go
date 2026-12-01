package web

import (
	"strings"
	"sync"
	"time"
)

// Sign-in throttling: after maxFailures failed sign-ins for one username
// within failureWindow, sign-ins for it are refused until the window ends.
// Usernames are counted whether or not an account has them, so throttling
// does not reveal which usernames exist.
const (
	maxFailures   = 5
	failureWindow = 15 * time.Minute
)

// throttle counts recent failed sign-ins per username, compared without case.
// It is kept in memory: a restart forgets it.
type throttle struct {
	mu       sync.Mutex
	failures map[string]failures
}

// failures is one username's failed sign-ins since first.
type failures struct {
	count int
	first time.Time
}

func newThrottle() *throttle {
	return &throttle{failures: map[string]failures{}}
}

// allow reports whether a sign-in for username may be tried at now.
func (t *throttle) allow(username string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, ok := t.failures[strings.ToLower(username)]
	return !ok || f.count < maxFailures || now.Sub(f.first) >= failureWindow
}

// fail records a failed sign-in for username at now.
func (t *throttle) fail(username string, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, f := range t.failures {
		if now.Sub(f.first) >= failureWindow {
			delete(t.failures, k)
		}
	}
	key := strings.ToLower(username)
	f := t.failures[key]
	if f.count == 0 {
		f.first = now
	}
	f.count++
	t.failures[key] = f
}

// reset forgets username's failed sign-ins after it signs in.
func (t *throttle) reset(username string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.failures, strings.ToLower(username))
}
