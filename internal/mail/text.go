package mail

import (
	"encoding/json"
	"html"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/occupysaas/whisperwell/web/src/locales"
	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"
)

const fallback = "en"

var languages = locales.Languages()

var catalogs = sync.OnceValue(func() map[string]map[string]string {
	all := map[string]map[string]string{}
	for _, l := range languages {
		data, err := locales.Files.ReadFile(l.Code + ".json")
		if err != nil {
			panic(err)
		}
		messages := map[string]string{}
		if err := json.Unmarshal(data, &messages); err != nil {
			panic(err)
		}
		all[l.Code] = messages
	}
	return all
})

// Known says whether there are translations for a language, such as pt-BR.
func Known(language string) bool {
	_, ok := catalogs()[language]
	return ok
}

// Translate falls back to English for individual missing messages too.
func Translate(language, key string) string {
	return translate(catalogs(), language, key, 0)
}

func translate(all map[string]map[string]string, code, key string, n int) string {
	if all[code][key] == "" {
		code = fallback
	}
	return form(code, all[code][key], n)
}

func form(code, text string, n int) string {
	if !strings.Contains(text, "|") {
		return text
	}
	tag := language.Make(code)
	selectForm := func(i int) plural.Form {
		f := plural.Cardinal.MatchPlural(tag, i, 0, 0, 0, 0)
		// Older CLDR versions give Hebrew multiples of ten their own form.
		if code == "he" && f == plural.Many {
			return plural.Other
		}
		return f
	}
	forms := strings.Split(text, "|")
	seen := map[plural.Form]bool{}
	want := selectForm(n)
	for _, sample := range []int{1, 2, 3, 5, 0, 11, 100} {
		f := selectForm(sample)
		if f == want && len(seen) < len(forms) {
			return strings.TrimSpace(forms[len(seen)])
		}
		seen[f] = true
	}
	return strings.TrimSpace(forms[len(forms)-1])
}

func direction(language string) string {
	for _, l := range languages {
		if l.Code == language {
			return l.Dir
		}
	}
	return "ltr"
}

// Phrase is a message in the reader's language with Values in its {places}.
type Phrase struct {
	Key    string
	Values map[string]string
}

var place = regexp.MustCompile(`\{\w+\}`)

func (p Phrase) fill(language string, words, value func(string) string) string {
	n, _ := strconv.Atoi(p.Values["count"])
	text := translate(catalogs(), language, p.Key, n)
	var out strings.Builder
	end := 0
	for _, at := range place.FindAllStringIndex(text, -1) {
		out.WriteString(words(text[end:at[0]]))
		out.WriteString(value(clean(p.Values[text[at[0]+1:at[1]-1]])))
		end = at[1]
	}
	out.WriteString(words(text[end:]))
	return out.String()
}

// In is the phrase for a message in the app. What reads it arranges the names in it.
func (p Phrase) In(language string) string { return p.fill(language, same, same) }

func same(s string) string { return s }

func (p Phrase) text(language string) string {
	value := same
	if direction(language) == "rtl" {
		// Keeps a left-to-right name from reordering the words around it.
		value = func(s string) string { return "\u2068" + s + "\u2069" }
	}
	return p.fill(language, same, value)
}

func (p Phrase) html(language string) string {
	return p.fill(language, html.EscapeString, func(s string) string { return "<bdi>" + html.EscapeString(s) + "</bdi>" })
}

// clean puts text that people chose on one line. A line break in a header
// could otherwise begin another header.
func clean(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s))
}
