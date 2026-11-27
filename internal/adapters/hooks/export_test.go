package hooks

import "time"

// SetTiming replaces the delivery timing for a test and returns a function
// that restores it.
func SetTiming(n int, perAttempt, firstBackoff time.Duration) func() {
	oa, ot, ob := attempts, timeout, backoff
	attempts, timeout, backoff = n, perAttempt, firstBackoff
	return func() { attempts, timeout, backoff = oa, ot, ob }
}
