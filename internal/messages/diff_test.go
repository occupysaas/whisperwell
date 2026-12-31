package messages

import "testing"

func TestHTMLDiff(t *testing.T) {
	got := htmlDiff("<p>See <b>this</b> now</p>", "<p>See &lt;that&gt; now</p>")
	if got != `<div><p>See <span class="highlight_text_deleted">this</span> <span class="highlight_text_inserted">&lt;that&gt;</span> now</p></div>` {
		t.Fatal(got)
	}
}
