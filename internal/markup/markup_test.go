package markup

import (
	"strings"
	"testing"
)

func TestMarkup(t *testing.T) {
	for _, tt := range [][2]string{
		{Channel(7, "Tea & cake"), "[#Tea &amp; cake](#narrow/channel/7-Tea-.26-cake)"},
		{Channel(7, "Plan"), "#**Plan**"},
		{Quote("a\n   ````b"), "`````quote\na\n   ````b\n`````"},
		{Quote("a\r```\r\nb"), "````quote\na\n```\nb\n````"},
		{Quote("a"), "```quote\na\n```"},
		{Cut("éééé", 3, "."), "éé."},
	} {
		if tt[0] != tt[1] {
			t.Errorf("got %q, want %q", tt[0], tt[1])
		}
	}
	if long := []rune(Content(strings.Repeat("é", MaxContent+1))); len(long) != MaxContent {
		t.Errorf("%d characters", len(long))
	}
}
