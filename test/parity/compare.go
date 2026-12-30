package parity

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// Difference is a place where two answers aren't the same. A nil value with
// Missing means that the place isn't there.
type Difference struct {
	Case string `json:"case"`
	// Request is the request and its values, as in the saved answers. In
	// differences.json, this and Case can be "any".
	Request string `json:"request"`
	At      string `json:"at"`
	Zulip   any    `json:"zulip"`
	Ours    any    `json:"ours"`
	// Why is only for differences that we want.
	Why string `json:"why"`
}

type missing struct{}

func (missing) MarshalJSON() ([]byte, error) { return []byte(`"(missing)"`), nil }

func (d Difference) String() string {
	return fmt.Sprintf("%s\n\t%s\n\tat %s: Zulip has %s, we have %s", d.Case, d.Request, d.At, text(d.Zulip), text(d.Ours))
}

//go:embed differences.json
var differencesFile []byte

// Wanted reads the differences that we want.
func Wanted() ([]Difference, error) {
	var all []Difference
	if err := json.Unmarshal(differencesFile, &all); err != nil {
		return nil, fmt.Errorf("differences.json: %w", err)
	}
	for _, d := range all {
		if d.Case == "" || d.Request == "" || d.At == "" || d.Why == "" {
			return nil, fmt.Errorf("differences.json: %+v needs a case, a request, a place and a reason", d)
		}
	}
	return all, nil
}

// Compare finds the differences between Zulip's answers and ours. Ours may end
// earlier if it waits for an operation.
func Compare(c Case, zulip, ours Result) []Difference {
	var all []Difference
	if len(ours.Steps) > len(zulip.Steps) || ours.Waiting == "" && len(ours.Steps) != len(zulip.Steps) {
		return []Difference{{Case: c.ID(), Request: "all", At: "requests", Zulip: len(zulip.Steps), Ours: len(ours.Steps)}}
	}
	for i, step := range ours.Steps {
		request := step.question()
		compare("", plain(zulip.Steps[i]), plain(step), func(at string, a, b any) {
			all = append(all, Difference{Case: c.ID(), Request: request, At: at, Zulip: a, Ours: b})
		})
	}
	return all
}

// question is the request with its values.
func (s Step) question() string {
	if len(s.Values) == 0 {
		return s.Request
	}
	return s.Request + " " + text(s.Values)
}

// Stale returns the wanted differences that weren't found although their request
// was compared. reached has the requests of each case that waits for something.
func Stale(wanted []Difference, used map[int]int, reached map[string][]string) []Difference {
	var all []Difference
	for i, w := range wanted {
		requests, waits := reached[w.Case]
		if used[i] == 0 && (!waits || w.Request != "any" && slices.Contains(requests, w.Request)) {
			all = append(all, w)
		}
	}
	return all
}

// plain gives a value the types that it has after it was saved.
func plain(value any) any {
	var out any
	decoder := json.NewDecoder(strings.NewReader(text(value)))
	decoder.UseNumber()
	if err := decoder.Decode(&out); err != nil {
		panic(err) // it was just written
	}
	return out
}

func compare(at string, a, b any, found func(at string, a, b any)) {
	x, isObject := a.(map[string]any)
	y, both := b.(map[string]any)
	if isObject && both {
		all := maps.Clone(x)
		maps.Copy(all, y)
		for _, name := range slices.Sorted(maps.Keys(all)) {
			place := strings.TrimPrefix(at+"."+name, ".")
			one, inA := x[name]
			two, inB := y[name]
			switch {
			case !inA:
				found(place, missing{}, two)
			case !inB:
				found(place, one, missing{})
			default:
				compare(place, one, two, found)
			}
		}
		return
	}
	p, isList := a.([]any)
	q, both := b.([]any)
	if isList && both && len(p) == len(q) {
		for i := range p {
			compare(fmt.Sprintf("%s[%d]", at, i), p[i], q[i], found)
		}
		return
	}
	if !reflect.DeepEqual(a, b) {
		found(at, a, b)
	}
}

// index is a place in a list. In differences.json, [] means any of them.
var index = regexp.MustCompile(`\[\d+\]`)

// Unwanted leaves out the differences that are in the list. used counts how
// often each of them was found.
func Unwanted(found, wanted []Difference, used map[int]int) []Difference {
	return slices.DeleteFunc(found, func(d Difference) bool {
		for i, w := range wanted {
			if (w.Case == "any" || w.Case == d.Case) && (w.Request == "any" || w.Request == d.Request) && (w.At == d.At || w.At == index.ReplaceAllString(d.At, "[]")) && text(w.Zulip) == text(d.Zulip) && text(w.Ours) == text(d.Ours) {
				used[i]++
				return true
			}
		}
		return false
	})
}

// Write saves an answer of Zulip in dir.
func Write(dir string, c Case, r Result) error {
	name := filepath.Join(dir, filepath.FromSlash(c.ID())+".json")
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	data, err := Encode(r)
	if err != nil {
		return err
	}
	return os.WriteFile(name, data, 0o644)
}

// Encode gives the text of a saved answer.
func Encode(r Result) ([]byte, error) {
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	err := encoder.Encode(r)
	return []byte(out.String()), err
}

// Load reads a saved answer.
func Load(dir string, c Case) (Result, error) {
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(c.ID())+".json"))
	if err != nil {
		return Result{}, err
	}
	var r Result
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	err = decoder.Decode(&r)
	return r, err
}
