package server

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// Every operation in the contract is in one of these lists, or needs a session.
// A new operation for administrators has to be added here.
var (
	open = []string{
		"GET /whisperwell/1/session", "POST /whisperwell/1/session", "DELETE /whisperwell/1/session",
		"GET /whisperwell/1/oidc",
		// From the provider, whose signature they check.
		"POST /whisperwell/1/oidc/logout", "POST /whisperwell/1/oidc/logout/{provider}",
		"POST /whisperwell/1/password", "POST /whisperwell/1/password/forgotten",
		"POST /whisperwell/1/join", "POST /whisperwell/1/join/look", "POST /whisperwell/1/join/address", "POST /whisperwell/1/join/provider",
	}
	adminOperations = []string{
		"GET /whisperwell/1/people", "POST /whisperwell/1/people/{userId}/link",
		"POST /whisperwell/1/invitation/{invitationId}/link", "DELETE /whisperwell/1/people/{userId}/oidc-link",
		"GET /whisperwell/1/group/{groupId}/member",
		"GET /whisperwell/1/sign-in-settings", "PUT /whisperwell/1/sign-in-settings",
		"GET /whisperwell/1/email", "POST /whisperwell/1/email/test", "POST /whisperwell/1/email/password-link",
		"GET /whisperwell/1/retention", "GET /whisperwell/1/history", "GET /whisperwell/1/exports/{exportId}",
	}
)

func TestWhoMayUseOperations(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Paths map[string]map[string]json.RawMessage
	}
	if err := json.Unmarshal(data, &contract); err != nil {
		t.Fatal(err)
	}
	s, _, mei, _, _ := newPeopleSite(t)
	stranger := s.anonymous()
	seen := 0
	for path, methods := range contract.Paths {
		if !strings.HasPrefix(path, "/whisperwell/") {
			continue // TestZulipAccess checks these
		}
		for method := range methods {
			op := strings.ToUpper(method) + " " + path
			if slices.Contains(open, op) {
				seen++
				continue
			}
			address := strings.NewReplacer("{userId}", s.ada, "{groupId}", "1", "{tokenId}", "1", "{invitationId}", "1").Replace(path)
			stranger.want(401, strings.ToUpper(method), address, "{}")
			if slices.Contains(adminOperations, op) {
				seen++
				mei.want(403, strings.ToUpper(method), address, "{}")
			}
		}
	}
	if want := len(open) + len(adminOperations); seen != want {
		t.Errorf("found %d of the %d operations listed here in the contract", seen, want)
	}
}
