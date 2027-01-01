package markup

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestKatexIsWhatNpmHas(t *testing.T) {
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(katexSource))); got != "45fbe318fea878fdc0a111913dc1f87894b2c439360d0228c086ef313f213efc" {
		t.Errorf("katex.min.js is another file: %s", got)
	}
}

func TestMath(t *testing.T) {
	// A busy computer can need more than the usual time. No other test runs meanwhile.
	usual := mathTime
	mathTime = 5 * time.Second
	defer func() { mathTime = usual }()
	for in, want := range map[string]string{
		`$$\href{javascript:alert(1)}{x}$$`:                      `<mtext>\href</mtext>`,
		`$$\includegraphics{https://example.com/x.png}$$`:        `<mtext>\includegraphics</mtext>`,
		`$$\htmlStyle{color:red}{x}$$`:                           `<mtext>\htmlStyle</mtext>`,
		`$$\text{</math><img src=x onerror=alert(1)>}$$`:         `<mtext>&lt;/math&gt;&lt;img src=x onerror=alert(1)&gt;</mtext>`,
		"$$\\text{`x` ***y*** @**Ada**}$$ `$$z$$`":               "<annotation encoding=\"application/x-tex\">\\text{`x` ***y*** @**Ada**}</annotation></semantics></math></span></span> <code>$$z$$</code>",
		"```math\n\\begin{align}x&=1\\\\y&=2\\end{align}\n```":   `<mtd class="mml-eqn-num"></mtd>`,
		`$$\color{red}x$$`:                                       `<mstyle mathcolor="red"><mi>x</mi></mstyle>`,
		`$$\boxed{x}$$`:                                          `<menclose notation="box">`,
		`$$\frac{\sqrt[3]{x}}{\hat y}$$`:                         `<mfrac><mroot><mi>x</mi><mn>3</mn></mroot><mover accent="true">`,
		"```math\n\\begin{pmatrix}a&b\\\\c&d\\end{pmatrix}\n```": `<mtable rowspacing="0.16em" columnalign="center center" columnspacing="1em"><mtr><mtd>`,
		`$$\def\a{\a\a}\a$$`:                                     `<span class="tex-error">$$\def\a{\a\a}\a$$</span>`,
	} {
		r, err := Render(t.Context(), in, Options{})
		if err != nil || !strings.Contains(r.HTML, want) {
			t.Errorf("%s: %s (%v), want %s", in, r.HTML, err, want)
		}
		for _, bad := range []string{"<img", "<script", " href=\"", " style=\"", "<a"} {
			if strings.Contains(strings.ReplaceAll(r.HTML, "<annotation", ""), bad) {
				t.Errorf("%s: %s has %s", in, r.HTML, bad)
			}
		}
	}
}

// What KaTeX writes is checked again, whatever it is.
func TestReadMath(t *testing.T) {
	const good = `<span class="katex"><math xmlns="http://www.w3.org/1998/Math/MathML"><semantics><mrow><mi>x</mi></mrow></semantics></math></span>`
	if m, ok := readMath(good); !ok || m.count() != 5 {
		t.Error("refused", good)
	}
	for _, bad := range []string{
		"", "x", "<math>", "<math></math><math></math>", "<math></math>x", "<math><mi></math></mi>", "<math><math></math></math>", "<mi>x</mi>",
		"<math><script>x</script></math>", "<math><mi onclick=x>x</mi></math>", "<math><mi style=x>x</mi></math>", `<math><mi mathcolor="url(x)">x</mi></math>`,
		`<math><annotation encoding="text/html">x</annotation></math>`, "<math><annotation-xml></annotation-xml></math>", "<math><mglyph src=x></mglyph></math>",
		"<math><!-- x --></math>", "<math><style></style></math>", "<span><math></math>", "<math>" + strings.Repeat("<mrow>", 200) + strings.Repeat("</mrow>", 200) + "</math>",
	} {
		if m, ok := readMath(bad); ok {
			t.Errorf("accepted %s: %+v", bad, m)
		}
	}
}

func TestMathLimits(t *testing.T) {
	deep := strings.Repeat(`\frac{1}{`, 900) + "x" + strings.Repeat("}", 900)
	for _, in := range []string{deep, strings.Repeat("{", 4900) + strings.Repeat("}", 4900), strings.Repeat(`\sqrt x`, 1400), strings.Repeat(`\begin{matrix}`, 300)} {
		r, err := Render(t.Context(), "```math\n"+in+"\n```\n**after**", Options{})
		if err != nil || !strings.Contains(r.HTML, "<strong>after</strong>") {
			t.Errorf("%.20s: %v %.100s", in, err, r.HTML)
		}
	}
	// The next formula works again.
	for range 3 {
		if r, err := Render(t.Context(), "$$x$$", Options{}); err != nil || !strings.Contains(r.HTML, "<mi>x</mi>") {
			t.Error(r.HTML, err)
		}
	}
	for _, left := range []mathLimit{{0, time.Second}, {time.Second, 0}, {time.Nanosecond, time.Second}} {
		if out, ok := typeset(t.Context(), &left, "x", false); ok {
			t.Error("typeset without time", out)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if out, ok := typeset(ctx, &mathLimit{time.Second, time.Second}, "x", false); ok {
		t.Error("typeset for nobody", out)
	}
	// Waiting for others takes nothing of a formula's own time.
	left := mathLimit{time.Second, time.Minute}
	a, b := <-engines, <-engines
	time.AfterFunc(1100*time.Millisecond, func() { engines <- a; engines <- b })
	if _, ok := typeset(t.Context(), &left, "x", false); !ok {
		t.Error("not typeset after waiting")
	}
}

func TestWithoutMath(t *testing.T) {
	r, err := Render(t.Context(), "Is $$x < 1$$ or $$y > \\&$$?\n```math\nz\n```", Options{})
	if err != nil {
		t.Fatal(err)
	}
	got := WithoutMath(r.HTML)
	for _, want := range []string{">x &lt; 1</span>", ">y &gt; \\&amp;</span>", ">z</span>"} {
		if !strings.Contains(got, want) || strings.Contains(got, "<m") {
			t.Errorf("%s, want %s", got, want)
		}
	}
	if !strings.Contains(r.Text, "Is $$x < 1$$ or $$y > \\&$$?") {
		t.Error(r.Text)
	}
}
