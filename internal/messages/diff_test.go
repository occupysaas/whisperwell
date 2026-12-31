package messages

import "testing"

func TestHTMLDiff(t *testing.T) {
	got := htmlDiff("<p>See <b>this</b> now</p>", "<p>See &lt;that&gt; now</p>")
	if got != `<div><p>See <span class="highlight_text_deleted">this</span> <span class="highlight_text_inserted">&lt;that&gt;</span> now</p></div>` {
		t.Fatal(got)
	}
}

func TestFormulaDiff(t *testing.T) {
	math := func(source string) string {
		return `<p>So <math xmlns="http://www.w3.org/1998/Math/MathML"><semantics><mrow><mi>x</mi></mrow><annotation encoding="application/x-tex">` + source + `</annotation></semantics></math></p>`
	}
	if got := htmlDiff(math("x"), math("y")); got != `<div><p>So <span class="highlight_text_deleted">x</span> <span class="highlight_text_inserted">y</span></p></div>` {
		t.Error(got)
	}
}
