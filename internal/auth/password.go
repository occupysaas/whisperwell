package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/occupysaas/whisperwell/internal/httpapi"
	"golang.org/x/crypto/argon2"
)

// Argon2id with the settings of the hash, so they can be raised later without
// breaking older hashes.
const (
	argonTime   = 2
	argonMemory = 19 * 1024 // KiB
	argonLanes  = 1
)

// noPassword is compared when an email address is unknown, so that the answer
// takes as long as for a wrong password.
var noPassword = hashPassword(rand.Text())

func hashPassword(password string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt) // never fails
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonLanes, 32)
	b64 := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonLanes, b64(salt), b64(key))
}

type passwordHash struct {
	memory, time uint32
	lanes        uint8
	salt, key    []byte
}

func parsePassword(hash string) *passwordHash {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return nil
	}
	var memory, time uint32
	var lanes uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &lanes); err != nil || lanes == 0 || time == 0 || memory == 0 {
		return nil
	}
	salt, saltErr := base64.RawStdEncoding.DecodeString(parts[4])
	want, keyErr := base64.RawStdEncoding.DecodeString(parts[5])
	if saltErr != nil || keyErr != nil || len(salt) != 16 || len(want) != 32 {
		return nil
	}
	return &passwordHash{memory, time, lanes, salt, want}
}

func (h *passwordHash) matches(password string) bool {
	got := argon2.IDKey([]byte(password), h.salt, h.time, h.memory, h.lanes, uint32(len(h.key)))
	return subtle.ConstantTimeCompare(got, h.key) == 1
}

// gate lets only so many in at once.
type gate chan struct{}

// hashing is for passwords from people who aren't signed in. Each check takes 19 MiB, and if
// nobody knows where requests come from, no limit stops someone who tries many addresses.
var hashing = make(gate, max(1, min(4, runtime.GOMAXPROCS(0))))

// longestQueue is how long a sign-in waits for its turn.
const longestQueue = 5 * time.Second

var errBusy = httpapi.Fail(http.StatusServiceUnavailable, "The server is busy. Try again in a moment.")

// enter waits for a place. The caller gives it back with done.
func (g gate) enter(ctx context.Context) (done func(), err error) {
	timer := time.NewTimer(longestQueue)
	defer timer.Stop()
	select {
	case g <- struct{}{}:
		return func() { <-g }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, errBusy
	}
}

func passwordMatches(password, hash string) bool {
	h := parsePassword(hash)
	return h != nil && h.matches(password)
}

// HashPassword is for a password that doesn't come from a request.
func HashPassword(password string) string { return hashPassword(password) }
