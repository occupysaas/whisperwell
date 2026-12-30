package parity

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

//go:generate go run ./page

// Built reads the operations that work from api/built.txt.
func Built(name string) ([]string, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	all := []string{}
	for line := range strings.Lines(string(data)) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			all = append(all, line)
		}
	}
	return all, nil
}

// leftOut says what each area doesn't ask, and why.
var leftOut = map[string][]string{
	"access": {
		"Rate limits. Ours only count wrong keys so far, and the real Zulip in the tests has none.",
		"Incoming webhooks and their keys. B1 adds them.",
	},
	"events": {"Everything but one direct message. M4 adds the rest. This case shows that the tool can save events."},
	"files": {
		"Previews, and pictures that are hostile. The third part of M8 adds them. Until then a preview address is the same 404 as a missing file.",
		"Headers, ranges and how much may be stored. The saved answers keep only a few headers, so Go tests check those.",
	},
	"invitations": {"Accepting one. Zulip has pages for that and no operations, and ours is our own."},
}

// Page writes docs/compat/parity.md. TestParity makes sure that it's true: a
// case that isn't listed as different or waiting has to be the same.
func Page(root string) ([]byte, error) {
	wanted, err := Wanted()
	if err != nil {
		return nil, err
	}
	built, err := Built(filepath.Join(root, "api", "built.txt"))
	if err != nil {
		return nil, err
	}
	if err := checkWaits(root); err != nil {
		return nil, err
	}
	var out strings.Builder
	out.WriteString(`# Compared with a real Zulip

Written by ` + "`go generate ./test/parity`" + `. Don't edit it.

The same requests go to Whisperwell and to the Zulip version in
[upstream.md](../upstream.md), and the answers have to be the same. CI checks both. A case
says what it shows and which of Zulip's own tests it was made from. There is no
percentage: many of those tests check several things at once, or only Zulip's
inside.

- **Same:** every answer is like Zulip's, apart from the differences below that are everywhere.
- **Differs on purpose:** [decisions.md](decisions.md) gives the reasons.
- **Not yet:** it needs an operation that isn't built. Whatever comes before that is compared.
`)
	out.WriteString("\nEverywhere:\n\n")
	for _, d := range wanted {
		if d.Case == "any" {
			fmt.Fprintf(&out, "- `%s`: Zulip has `%s`, we have `%s`. %s.\n", d.At, text(d.Zulip), text(d.Ours), d.Why)
		}
	}
	area := ""
	end := func() {
		if len(leftOut[area]) > 0 {
			out.WriteString("\nNot asked:\n\n")
			for _, line := range leftOut[area] {
				out.WriteString("- " + line + "\n")
			}
		}
	}
	for _, c := range Cases {
		if c.Area != area {
			end()
			area = c.Area
			fmt.Fprintf(&out, "\n## %s%s\n\n| Case | State | From |\n|---|---|---|\n", strings.ToUpper(area[:1]), area[1:])
		}
		places := 0
		for _, d := range wanted {
			if d.Case == c.ID() {
				places++
			}
		}
		state := []string{}
		if places > 0 {
			state = append(state, fmt.Sprintf("differs on purpose in %d places", places))
		}
		if operation := waitsFor(c, built); operation != "" {
			state = append(state, "not yet: `"+operation+"`")
		}
		if _, err := os.Stat(filepath.Join(root, "test/parity/answers", c.ID()+".json")); os.IsNotExist(err) {
			state = append(state, "awaiting recording")
		} else if err != nil {
			return nil, err
		}
		if len(state) == 0 {
			state = append(state, "same")
		}
		from := []string{}
		for _, test := range c.From {
			from = append(from, "`"+test+"`")
		}
		fmt.Fprintf(&out, "| %s | %s | %s |\n", c.Shows, strings.Join(state, "; "), strings.Join(from, ", "))
	}
	end()
	return []byte(strings.ReplaceAll(out.String(), "in 1 places", "in 1 place")), nil
}

// checkWaits finds IDs in Waits that the contract doesn't have.
func checkWaits(root string) error {
	data, err := os.ReadFile(filepath.Join(root, "internal", "zulipapi", "operations.json"))
	if err != nil {
		return err
	}
	var all []struct{ ID string }
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	known := map[string]bool{}
	for _, o := range all {
		known[o.ID] = true
	}
	for _, c := range Cases {
		for _, operation := range c.Waits {
			if !known[operation] {
				return fmt.Errorf("%s waits for %s, which isn't in the contract", c.ID(), operation)
			}
		}
	}
	return nil
}

// waitsFor returns the first operation that a case needs and that isn't built.
func waitsFor(c Case, built []string) string {
	for _, operation := range c.Waits {
		found := false
		for _, b := range built {
			found = found || b == operation
		}
		if !found {
			return operation
		}
	}
	return ""
}
