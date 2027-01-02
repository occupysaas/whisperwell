// Package slack answers programs that were made for Slack. So far it only has the
// identifiers that they get.
package slack

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Kind is the letter that an identifier begins with.
type Kind byte

// What programs can name.
const (
	App       Kind = 'A'
	Bot       Kind = 'B'
	Channel   Kind = 'C'
	Direct    Kind = 'D' // of two people, or with oneself
	File      Kind = 'F'
	Group     Kind = 'G' // a conversation of more people
	Usergroup Kind = 'S'
	Team      Kind = 'T'
	Person    Kind = 'U'
)

const kinds = "ABCDFGSTU"

// ID writes one of our numbers as Slack's identifiers look.
func ID(kind Kind, number int64) string {
	return fmt.Sprintf("%c%09s", kind, strings.ToUpper(strconv.FormatInt(number, 36)))
}

// ReadID takes only what ID writes, so that nothing has two identifiers.
func ReadID(id string) (kind Kind, number int64, ok bool) {
	if len(id) < 10 || strings.IndexByte(kinds, id[0]) < 0 {
		return 0, 0, false
	}
	number, err := strconv.ParseInt(id[1:], 36, 64)
	if err != nil || number <= 0 || ID(Kind(id[0]), number) != id {
		return 0, 0, false
	}
	return Kind(id[0]), number, true
}

const tail = 1_000_000

// TS is a message in its channel: the second when it was sent, and the end of its number.
func TS(sent time.Time, number int64) string {
	return fmt.Sprintf("%d.%06d", sent.Unix(), number%tail)
}

// Stamp is a TS that was read. The message is the one in the channel that was sent in this
// second and whose number ends with End. After an import there can be two: then it names neither.
type Stamp struct {
	Second time.Time
	End    int64
}

// ReadTS reads what a program sends to name a message. It has to be whole.
func ReadTS(ts string) (Stamp, bool) {
	second, end, _ := strings.Cut(ts, ".")
	s, err := strconv.ParseInt(second, 10, 64)
	n, err2 := strconv.ParseInt(end, 10, 64)
	if err != nil || err2 != nil || s < 0 || n < 0 || s > math.MaxInt32*100 || fmt.Sprintf("%d.%06d", s, n) != ts || n >= tail {
		return Stamp{}, false
	}
	return Stamp{time.Unix(s, 0).UTC(), n}, true
}
