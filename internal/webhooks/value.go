package webhooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
)

// errShape is what reading a value panics with when a request doesn't have what its tool
// always sends. shaped turns it into an error.
var errShape = errors.New("webhooks: not what the tool sends")

func shaped(err *error) {
	switch r := recover(); r {
	case nil:
	case errShape:
		*err = errShape
	default:
		panic(r)
	}
}

// value is a part of the JSON that a tool sent. A missing one is nil, like null.
type value struct{ any }

func parse(data []byte) (value, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var v any
	if err := decoder.Decode(&v); err != nil {
		return value{}, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return value{}, errors.New("webhooks: more than one value")
	}
	return value{v}, nil
}

// at is a member of an object, or of one inside it. All but the last have to be there.
func (v value) at(names ...string) value {
	for _, name := range names {
		object, ok := v.any.(map[string]any)
		if !ok {
			panic(errShape)
		}
		v = value{object[name]}
	}
	return v
}

// has says whether an object has this member, even as null.
func (v value) has(name string) bool {
	object, ok := v.any.(map[string]any)
	if !ok {
		panic(errShape)
	}
	_, ok = object[name]
	return ok
}

// some says whether there is something: not null, false, 0, or an empty text or list.
func (v value) some() bool {
	switch x := v.any.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		n, err := x.Float64()
		return err != nil || n != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

// text is a text without the character that PostgreSQL can't save.
func (v value) text() string {
	s, ok := v.any.(string)
	if !ok {
		panic(errShape)
	}
	return strings.ReplaceAll(s, "\x00", "")
}

func (v value) textOr(other string) string {
	if v.any == nil {
		return other
	}
	return v.text()
}

// number is a whole number, as text.
func (v value) number() string {
	n, ok := v.any.(json.Number)
	if !ok {
		panic(errShape)
	}
	if _, err := strconv.ParseInt(n.String(), 10, 64); err != nil {
		panic(errShape)
	}
	return n.String()
}

func (v value) yes() bool {
	b, ok := v.any.(bool)
	if !ok {
		panic(errShape)
	}
	return b
}

func (v value) list() []value {
	list, ok := v.any.([]any)
	if !ok {
		panic(errShape)
	}
	all := make([]value, len(list))
	for i := range list {
		all[i] = value{list[i]}
	}
	return all
}
