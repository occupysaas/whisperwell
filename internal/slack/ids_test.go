package slack

import (
	"math"
	"testing"
	"time"
)

func TestIDs(t *testing.T) {
	for _, n := range []int64{1, 35, 36, 1234567, math.MaxInt64} {
		for _, k := range []byte(kinds) {
			id := ID(Kind(k), n)
			if kind, number, ok := ReadID(id); !ok || kind != Kind(k) || number != n || len(id) < 10 {
				t.Errorf("%s: %c %d %v", id, kind, number, ok)
			}
		}
	}
	if got := ID(Channel, 38); got != "C000000012" {
		t.Error(got)
	}
	for _, wrong := range []string{"", "C", "C12", "c000000012", "C00000001a", "X000000012", "C0000000012", "C000000000", "C-00000012", "C+00000012", "C00000001_", "general", "CZZZZZZZZZZZZZZZZZ"} {
		if kind, n, ok := ReadID(wrong); ok {
			t.Errorf("%q is %c %d", wrong, kind, n)
		}
	}
}

func TestTimes(t *testing.T) {
	sent := time.Date(2024, 5, 22, 9, 26, 41, 987654321, time.FixedZone("", 3600))
	for number, want := range map[int64]string{123: "1716366401.000123", 7_000_123: "1716366401.000123", 999_999: "1716366401.999999"} {
		ts := TS(sent, number)
		if s, ok := ReadTS(ts); ts != want || !ok || !s.Second.Equal(sent.Truncate(time.Second)) || s.End != number%tail {
			t.Errorf("%d: %s, %+v", number, ts, s)
		}
	}
	for _, wrong := range []string{"", ".", "1716366401", "1716366401.", "1716366401.123", "1716366401.0000123", "1716366401.-00123", "-1.000123", "01716366401.000123", " 1716366401.000123", "1e9.000123", "99999999999999.000123", "now"} {
		if s, ok := ReadTS(wrong); ok {
			t.Errorf("%q is %+v", wrong, s)
		}
	}
}
