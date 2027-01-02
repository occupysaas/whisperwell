package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestReadParts(t *testing.T) {
	t.Parallel()
	parts, _, lost, err := readParts(`[
		{"type":"header","text":{"type":"plain_text","text":"Release 12"}},
		{"type":"section","text":{"type":"mrkdwn","text":"Ready?"}},
		{"type":"actions","block_id":"decide","elements":[
			{"type":"button","action_id":"yes","text":{"type":"plain_text","text":"Approve"},"style":"primary","value":"12"},
			{"type":"button","action_id":"no","text":{"type":"plain_text","text":"Reject"},"style":"loud","confirm":{"title":{"text":"Sure?"},"text":{"text":"It stops."},"confirm":{"text":"Stop"},"deny":{"text":"Back"}}},
			{"type":"workflow_button","text":{"text":"x"}}]},
		{"type":"section","block_id":"who","text":{"type":"mrkdwn","text":"*Reviewer*"},"accessory":{"type":"static_select","action_id":"pick","placeholder":{"text":"Choose"},
			"option_groups":[{"label":{"text":"Team"},"options":[{"text":{"text":"Ada"},"value":"a"},{"text":{"text":"Mei"},"value":"m"}]}],"initial_option":{"text":{"text":"Mei"},"value":"m"}}},
		{"type":"section","text":{"type":"mrkdwn","text":"End"}}]`, false)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(parts)
	want := `[{"text":"*Release 12*\n\nReady?"},{"controls":[{"kind":"button","block":"decide","action":"yes","text":"Approve","value":"12","style":"primary"},` +
		`{"kind":"button","block":"decide","action":"no","text":"Reject","confirm":{"title":"Sure?","text":"It stops.","yes":"Stop","no":"Back"}}]},` +
		`{"text":"*Reviewer*"},{"controls":[{"kind":"static_select","block":"who","action":"pick","text":"Choose","options":[{"text":"Ada","value":"a","group":"Team"},{"text":"Mei","value":"m","group":"Team"}],"chosen":["m"]}]},{"text":"End"}]`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if fmt.Sprint(lost) != "[workflow_button]" {
		t.Error(lost)
	}
	// Text alone has no parts, and a picture beside it isn't a control.
	for _, blocks := range []string{"", "[]", `[{"type":"section","text":{"text":"x"},"accessory":null}]`, `[{"type":"section","text":{"text":"x"},"accessory":{"type":"image","image_url":"https://example.com/a.png"}}]`} {
		if parts, _, _, err := readParts(blocks, false); parts != nil || err != nil {
			t.Error(blocks, parts, err)
		}
	}
	// What has no names gets some that differ.
	parts, named, _, err := readParts(`[{"type":"actions","elements":[{"type":"button","text":{"text":"a"}},{"type":"datepicker","initial_date":"2027-01-02"}]}]`, false)
	if err != nil || len(parts) != 1 {
		t.Fatal(parts, err)
	}
	if a, b := parts[0].Controls[0], parts[0].Controls[1]; a.Block == "" || a.Action == "" || a.Block != b.Block || a.Action == b.Action || !strings.Contains(named, `"block_id":"`+a.Block+`"`) || fmt.Sprint(b.Chosen) != "[2027-01-02]" {
		t.Error(a, b)
	}
}

func TestReadWrongParts(t *testing.T) {
	t.Parallel()
	button := func(more string) string {
		return `[{"type":"actions","elements":[{"type":"button","text":{"text":"a"},"action_id":"x"` + more + `}]}]`
	}
	choice := func(kind, options string) string {
		return `[{"type":"actions","elements":[{"type":"` + kind + `","options":[` + options + `]}]}]`
	}
	one := `{"text":{"text":"a"},"value":"1"}`
	for name, blocks := range map[string]string{
		"no list":           `{}`,
		"wrong kind":        `[{"type":5}]`,
		"too many":          `[` + strings.Repeat(`{"type":"divider"},`, 50) + `{"type":"divider"}]`,
		"same block":        `[{"type":"divider","block_id":"a"},{"type":"divider","block_id":"a"}]`,
		"no elements":       `[{"type":"actions","elements":[]}]`,
		"same action":       `[{"type":"actions","elements":[{"type":"button","text":{"text":"a"},"action_id":"x"},{"type":"button","text":{"text":"b"},"action_id":"x"}]}]`,
		"no text":           `[{"type":"actions","elements":[{"type":"button","text":{"text":" "}}]}]`,
		"script":            button(`,"url":"javascript:alert(1)"`),
		"no host":           button(`,"url":"https:///x"`),
		"long value":        button(`,"value":"` + strings.Repeat("x", 2001) + `"`),
		"empty confirm":     button(`,"confirm":{}`),
		"no options":        choice("static_select", ""),
		"same value":        choice("static_select", one+","+one),
		"no value":          choice("static_select", `{"text":{"text":"a"}}`),
		"script in options": choice("overflow", `{"text":{"text":"a"},"value":"1","url":"data:text/html,x"}`),
		"many in view":      choice("radio_buttons", strings.TrimSuffix(strings.Repeat(one+",", 11), ",")),
	} {
		_, _, _, err := readParts(blocks, false)
		var f failure
		if !errors.As(err, &f) || f.name != "invalid_blocks" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestReadPartsOdd(t *testing.T) {
	t.Parallel()
	for _, form := range []bool{false, true} {
		if _, _, _, err := readParts(`[null]`, form); err == nil {
			t.Error("a block that is nothing was taken")
		}
	}
	parts, _, _, err := readParts(`[{"type":"input","label":{"text":"n"},"element":{"type":"number_input","min_value":"5","max_value":"5"}},
		{"type":"input","label":{"text":"t"},"element":{"type":"datetimepicker","initial_date_time":99999999999999}}]`, true)
	if err != nil {
		t.Fatal(err)
	}
	if f := parts[0].Controls[0].Field; f.Least == nil || f.Greatest == nil || *f.Least != 5 || *f.Greatest != 5 {
		t.Error(f)
	}
	if at := parts[1].Controls[0].Chosen; len(at) > 0 {
		t.Error(at)
	}
}
