package slackapi

import (
	"regexp"
	"strings"
	"testing"
)

func TestMethods(t *testing.T) {
	all := Methods()
	steps := map[string]int{}
	scope := regexp.MustCompile(`^(KIND|[a-z.]+):[a-z.]+$`)
	for name, m := range all {
		steps[m.Step]++
		if !strings.Contains(m.Source, "node-slack-sdk") || m.Scopes == nil || m.Arguments == nil {
			t.Errorf("%s: %+v", name, m)
		}
		for _, s := range m.Scopes {
			if !scope.MatchString(s) {
				t.Errorf("%s: %q isn't a permission", name, s)
			}
		}
		for arg, a := range m.Arguments {
			if a.Type == "" || arg == "token" {
				t.Errorf("%s: %s is %q", name, arg, a.Type)
			}
		}
	}
	if steps["S2"] != 51 || steps["S3"] != 1 || steps["S4"] != 6 {
		t.Errorf("%v isn't what the design says", steps)
	}
	post := all["chat.postMessage"]
	if !post.Arguments["channel"].Required || post.Arguments["text"].Required || post.Arguments["blocks"].Type != "json" || post.Scopes[0] != "chat:write" {
		t.Errorf("%+v", post.Arguments)
	}
}

func TestFits(t *testing.T) {
	for answer, want := range map[string]string{
		`{"ok":true,"channel":"C1","ts":"1.2","message":{"text":"Hi","user":"U1","blocks":[{"new":1}]}}`: "",
		`{"ok":false,"error":"no_text"}`: "",
		`{"error":"no_text"}`:            "has no ok",
		`{"ok":true,"chanel":"C1"}`:      "chat.postMessage.chanel: Slack has no such field",
		`{"ok":true,"ts":1.2}`:           "chat.postMessage.ts is number, not string",
		`{"ok":true,"ts":null}`:          "ts is null",
		`{"ok":true,"message":[]}`:       "message isn't an object",
	} {
		err := Fits("chat.postMessage", []byte(answer))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", answer, err, want)
		}
	}
	for answer, want := range map[string]string{
		`{"ok":true,"messages":[{"reactions":{}}],"response_metadata":{"next_cursor":""}}`:   "messages[0].reactions isn't a list",
		`{"ok":true,"messages":[{"reactions":[{"count":1}]},{"reactions":[{"count":"1"}]}]}`: "messages[1].reactions[0].count is string, not number",
	} {
		if err := Fits("conversations.history", []byte(answer)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", answer, err, want)
		}
	}
	if Fits("calls.add", []byte(`{"ok":true}`)) == nil {
		t.Error("a method that isn't planned fits")
	}
}
