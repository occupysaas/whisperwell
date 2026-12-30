package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/occupysaas/whisperwell/internal/mail"
	"github.com/occupysaas/whisperwell/internal/store/storetest"
)

// A stranger who fills the queue must not use up someone else's tries.
func TestForgottenQueueFull(t *testing.T) {
	db := storetest.New(t)
	s := &Service{DB: db, Mail: &mail.Sender{}, Origin: func(*http.Request) string { return "https://whisperwell.example.com" }}
	s.waiting = make(chan struct{}) // full from the start
	for range maxForgottenHere + 1 {
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/whisperwell/1/password/forgotten", strings.NewReader(`{"email":"mei@example.com"}`))
		if err := s.forgottenPassword(w, r); err != nil || w.Code != http.StatusNoContent {
			t.Fatalf("a full queue answered %d, %v", w.Code, err)
		}
	}
	var counted int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM sign_in_attempts").Scan(&counted); err != nil {
		t.Fatal(err)
	}
	if counted != 0 {
		t.Errorf("%d counts for requests that were dropped", counted)
	}
}
