package events

import "time"

// Steps is what tests need to read a place from a number.
const Steps = steps

// Hurry makes heartbeats come soon and memory small, so that tests meet both.
func Hurry() {
	patience = func() time.Duration { return 700 * time.Millisecond }
	mostRecent = 20
}
