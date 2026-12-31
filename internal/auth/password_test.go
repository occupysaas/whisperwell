package auth

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestGate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := make(gate, 2)
		first, err := g.enter(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := g.enter(t.Context()); err != nil {
			t.Fatal(err)
		}
		// The third waits, and goes away after a while.
		began := time.Now()
		if _, err := g.enter(t.Context()); !errors.Is(err, errBusy) || time.Since(began) != longestQueue {
			t.Errorf("after %s: %v", time.Since(began), err)
		}
		// Or its turn comes.
		go func() {
			time.Sleep(time.Second)
			first()
		}()
		if _, err := g.enter(t.Context()); err != nil {
			t.Error(err)
		}
		gone, leave := context.WithCancel(t.Context())
		leave()
		if _, err := g.enter(gone); !errors.Is(err, context.Canceled) {
			t.Errorf("someone who left: %v", err)
		}
	})
}

func TestProviderNamesItsOwnAddresses(t *testing.T) {
	for _, c := range []struct {
		issuer, address string
		may             bool
	}{
		{"https://login.example.com", "https://login.example.com/token", true},
		{"https://login.example.com", "https://keys.example.net/keys", true},
		{"https://login.example.com", "http://127.0.0.1:9000/token", false},
		{"https://login.example.com", "https://localhost/token", false},
		{"https://login.example.com", "https://LOCALHOST./token", false},
		{"https://login.example.com", "http://[::1]/token", false},
		{"https://login.example.com", "https://0.0.0.0/token", false},
		{"http://127.0.0.1:9000", "http://127.0.0.1:9000/token", true},
		{"http://localhost:9000", "http://127.0.0.1:9000/token", true},
	} {
		if got := (&provider{OIDCConfig: OIDCConfig{Issuer: c.issuer}}).mayName(c.address); got != c.may {
			t.Errorf("%s may name %s: %t", c.issuer, c.address, got)
		}
	}
}
