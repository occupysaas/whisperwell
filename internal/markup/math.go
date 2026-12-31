package markup

import (
	"context"
	_ "embed"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"golang.org/x/net/html"
)

// KaTeX 0.17.0 as published on npm, the version that Zulip uses. Its licence is beside it.
//
//go:embed katex/katex.min.js
var katexSource string

// For all formulas of a message. Tests of what a formula looks like give it longer.
var mathTime = time.Second

const (
	mathWait  = 3 * time.Second // for a free engine, for all formulas of a message
	mathSize  = 128 << 10       // bytes of MathML for all formulas of a message
	mathDepth = 100
)

// An engine runs one formula at a time. Two are enough, as most take a few milliseconds,
// and limit the memory that formulas can use.
var engines = make(chan *engine, 2)

func init() { engines <- nil; engines <- nil }

type engine struct {
	vm  *goja.Runtime
	run goja.Callable
}

var katexProgram = sync.OnceValues(func() (*goja.Program, error) { return goja.Compile("katex.js", katexSource, false) })

// newEngine starts KaTeX in a JavaScript engine that has no files, network or clock.
func newEngine() (*engine, error) {
	program, err := katexProgram()
	if err != nil {
		return nil, err
	}
	vm := goja.New()
	vm.SetMaxCallStackSize(2000)
	if _, err := vm.RunProgram(program); err != nil {
		return nil, err
	}
	// Without trust, links, pictures and HTML in formulas are refused.
	f, err := vm.RunString(`(function (source, display) {
		return katex.renderToString(source, {displayMode: display, output: "mathml", trust: false, strict: "ignore", throwOnError: true, maxExpand: 1000, maxSize: 20})
	})`)
	if err != nil {
		return nil, err
	}
	run, ok := goja.AssertFunction(f)
	if !ok {
		return nil, errors.New("KaTeX has no function")
	}
	return &engine{vm, run}, nil
}

// mathLimit is what a message may still use.
type mathLimit struct{ run, wait time.Duration }

// typeset gives the MathML of a formula, or false if KaTeX can't read it or takes too long.
func typeset(ctx context.Context, left *mathLimit, source string, display bool) (string, bool) {
	if left.run <= 0 || left.wait <= 0 {
		return "", false
	}
	began := time.Now()
	timer := time.NewTimer(left.wait)
	defer timer.Stop()
	var e *engine
	select {
	case e = <-engines:
	case <-timer.C:
		left.wait = 0
		return "", false
	case <-ctx.Done():
		return "", false
	}
	left.wait -= time.Since(began)
	defer func() { engines <- e }()
	began = time.Now()
	defer func() { left.run -= time.Since(began) }()
	if e == nil {
		var err error
		if e, err = newEngine(); err != nil {
			e = nil
			return "", false
		}
	}
	ctx, cancel := context.WithTimeout(ctx, left.run-time.Since(began))
	defer cancel()
	vm := e.vm
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		vm.Interrupt("late")
		close(stopped)
	})
	out, err := e.run(goja.Undefined(), vm.ToValue(source), vm.ToValue(display))
	if !stop() {
		<-stopped
		e = nil // the next formula starts a new one
		return "", false
	}
	if err != nil {
		var refused *goja.Exception
		if !errors.As(err, &refused) {
			e = nil
		}
		return "", false
	}
	return out.String(), true
}

// formula adds one to n: as MathML, or as its source if that isn't possible.
func (p *parser) formula(n *node, source string, display bool) {
	if p.requests != nil {
		return // nothing in it can be looked up
	}
	if page, ok := typeset(p.ctx, &p.math, source, display); ok && p.mathBytes+len(page) <= mathSize {
		if m, ok := readMath(page); ok {
			p.mathBytes += len(page)
			p.count += m.count()
			p.check(0)
			if display {
				n = p.add(n, "span", "class", "katex-display")
			}
			n = p.add(p.add(n, "span", "class", "katex"), "span", "class", "katex-mathml")
			p.add(n, "math").formula, n.children[0].value = m, source
			return
		}
	}
	p.check(0)
	n = p.add(n, "span", "class", "tex-error")
	if display {
		n.math = true
	} else {
		source = "$$" + source + "$$"
	}
	c := p.add(n, "")
	c.value, c.quotes = source, display // as Zulip writes it
}

// mathNode is a part of a formula. Its writer knows only what is in mathTags and
// mathAttributes, so nothing else from KaTeX can reach a browser.
type mathNode struct {
	tag, text string
	attrs     []html.Attribute
	children  []*mathNode
}

var mathTags = set("math semantics annotation mrow mi mn mo ms mtext mspace mfrac msqrt mroot msub msup msubsup munder mover munderover mmultiscripts mprescripts none mtable mtr mtd mlabeledtr mstyle mpadded mphantom menclose merror")

var mathAttributes = set("accent accentunder columnalign columnlines columnspacing depth display displaystyle encoding fence form height largeop linebreak linethickness lspace mathbackground mathcolor mathsize mathvariant maxsize minsize movablelimits notation rowalign rowlines rowspacing rspace scriptlevel separator side stretchy symmetric voffset width")

// Sizes, colors and words. An address, a style or a script needs other characters.
var mathValue = regexp.MustCompile(`^[a-zA-Z0-9#.%+\- ]{1,1000}$`)

// numbered is the class of a cell in which the web app counts equations.
const numbered = "mml-eqn-num"

const mathSpace = "http://www.w3.org/1998/Math/MathML"

func set(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

// escapeAll also escapes quotation marks, as Zulip does in formulas.
var escapeAll = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#x27;")

// readMath reads what KaTeX wrote: one formula in a span.
func readMath(page string) (*mathNode, bool) {
	z := html.NewTokenizer(strings.NewReader(page))
	root := &mathNode{}
	open := []*mathNode{root}
	spans := 0
	for {
		now := open[len(open)-1]
		switch z.Next() {
		case html.ErrorToken:
			if len(open) != 1 || spans != 0 || len(root.children) != 1 || root.children[0].tag != "math" {
				return nil, false
			}
			return root.children[0], true
		case html.TextToken:
			text := string(z.Text())
			if len(open) == 1 {
				return nil, false
			}
			now.children = append(now.children, &mathNode{text: text})
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			if t.Data == "span" && len(open) == 1 {
				spans++
				continue
			}
			if !mathTags[t.Data] || len(open) > mathDepth || (t.Data == "math") != (len(open) == 1) {
				return nil, false
			}
			one := &mathNode{tag: t.Data}
			for _, a := range t.Attr {
				switch {
				case a.Key == "class" && a.Val == numbered:
					one.attrs = append(one.attrs, a)
				case a.Key == "xmlns" || a.Key == "class":
				case a.Key == "encoding" && t.Data == "annotation" && a.Val == "application/x-tex", mathAttributes[a.Key] && a.Key != "encoding" && mathValue.MatchString(a.Val):
					one.attrs = append(one.attrs, a)
				default:
					return nil, false
				}
			}
			now.children = append(now.children, one)
			if t.Type == html.StartTagToken {
				open = append(open, one)
			}
		case html.EndTagToken:
			t := z.Token()
			if t.Data == "span" && len(open) == 1 {
				spans--
				continue
			}
			if now.tag != t.Data || len(open) == 1 {
				return nil, false
			}
			open = open[:len(open)-1]
		default:
			return nil, false
		}
	}
}

func (m *mathNode) count() int {
	n := 1
	for _, c := range m.children {
		n += c.count()
	}
	return n
}

func (m *mathNode) write(b *strings.Builder) {
	if m.tag == "" {
		b.WriteString(escapeAll.Replace(m.text))
		return
	}
	if !mathTags[m.tag] {
		panic(ErrInvalid)
	}
	b.WriteString("<" + m.tag)
	if m.tag == "math" {
		b.WriteString(` xmlns="` + mathSpace + `"`)
	}
	for _, a := range m.attrs {
		if a.Key != "encoding" && (a.Key != "class" || a.Val != numbered) && (!mathAttributes[a.Key] || !mathValue.MatchString(a.Val)) {
			panic(ErrInvalid)
		}
		b.WriteString(" " + a.Key + `="` + strings.ReplaceAll(escape.Replace(a.Val), `"`, "&quot;") + `"`)
	}
	b.WriteByte('>')
	for _, c := range m.children {
		c.write(b)
	}
	b.WriteString("</" + m.tag + ">")
}

var written = regexp.MustCompile(`(?s)<math [^>]*>.*?<annotation encoding="application/x-tex">([^<]*)</annotation></semantics></math>`)

// WithoutMath puts the source of each formula in its place, for what reads the words of a
// message.
func WithoutMath(page string) string { return written.ReplaceAllString(page, "$1") }
