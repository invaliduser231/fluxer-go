package voice

import "time"

// SetGrantGrace shortens the wait for a grant that comes on its own.
func SetGrantGrace(d time.Duration) (restore func()) {
	old := grantGrace
	grantGrace = d
	return func() { grantGrace = old }
}
