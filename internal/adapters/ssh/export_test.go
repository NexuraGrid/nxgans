package ssh

import "time"

// SetKeepalive replaces the keepalive timing for a test and returns a
// function that restores it.
func SetKeepalive(interval time.Duration, count int) func() {
	oi, oc := keepaliveInterval, keepaliveCount
	keepaliveInterval, keepaliveCount = interval, count
	return func() { keepaliveInterval, keepaliveCount = oi, oc }
}
