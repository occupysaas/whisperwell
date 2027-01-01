package webhooks

import (
	"strings"
	"testing"
)

func TestDocument(t *testing.T) {
	text := func(s, marks string) string {
		if marks != "" {
			marks = `,"marks":[` + marks + `]`
		}
		return `{"type":"text","text":"` + s + `"` + marks + `}`
	}
	paragraph := func(s string) string { return `{"type":"paragraph","content":[` + s + `]}` }
	item := func(s string) string { return `{"type":"listItem","content":[` + s + `]}` }
	const strong, em, code = `{"type":"strong"}`, `{"type":"em"}`, `{"type":"code"}`
	for _, c := range [][2]string{
		{paragraph(text("Hello ", strong) + text("you", em) + text(" x`y ", code)), "**Hello** *you* ``x`y``"},
		{paragraph(text("`x", code)), "`` `x ``"},
		{paragraph(text("a", "") + `{"type":"hardBreak"}` + text("b", "")), "a\nb"},
		{paragraph(text("here", `{"type":"link","attrs":{"href":"https://example.com/a(b)"}}`)), "[here](https://example.com/a%28b%29)"},
		{paragraph(text("here", `{"type":"link","attrs":{"href":"javascript:alert(1)"}}`)), "here"},
		{paragraph(text("https://example.com", `{"type":"link","attrs":{"href":"https://example.com"}}`)), "https://example.com"},
		{paragraph(`{"type":"mention","attrs":{"id":"1","text":"@Kim Park"}},` + text(" see", "") + `,{"type":"emoji","attrs":{"shortName":":smile:"}}`), "**Kim Park** see:smile:"},
		{paragraph(`{"type":"date","attrs":{"timestamp":"1700000000000"}},{"type":"status","attrs":{"text":"DONE"}},{"type":"inlineCard","attrs":{"url":"https://example.com/x"}}`), "2023-11-14DONEhttps://example.com/x"},
		{`{"type":"heading","attrs":{"level":2},"content":[` + text("Title", "") + `]},` + paragraph(text("a", "")), "## Title\n\na"},
		{`{"type":"bulletList","content":[` + item(paragraph(text("a", ""))+`,{"type":"bulletList","content":[`+item(paragraph(text("b", "")))+`]}`) + `,` + item(paragraph(text("c", ""))) + `]}`, "* a\n  * b\n* c"},
		{`{"type":"orderedList","attrs":{"order":3},"content":[` + item(paragraph(text("a", ""))) + `,` + item(paragraph(text("b", ""))) + `]}`, "3. a\n4. b"},
		{`{"type":"taskList","content":[{"type":"taskItem","attrs":{"state":"DONE"},"content":[` + text("a", "") + `]},{"type":"taskItem","attrs":{"state":"TODO"},"content":[` + text("b", "") + `]}]}`, "* ✔ a\n* b"},
		{`{"type":"codeBlock","attrs":{"language":"go"},"content":[` + text(`x\n`+"```"+`\ny`, "") + `]}`, "```` go\nx\n```\ny\n````"},
		{`{"type":"codeBlock","content":[` + text("x", "") + `]}`, "```\nx\n```"},
		{`{"type":"blockquote","content":[` + paragraph(text("a", "")) + `,` + paragraph(text("b", "")) + `]}`, "> a\n> \n> b"},
		{`{"type":"panel","content":[` + paragraph(text("a", "")) + `]},{"type":"rule"},{"type":"mediaSingle","content":[{"type":"media"}]}`, "a\n\n---\n\n*(file)*"},
		{`{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableHeader","content":[` + paragraph(text("a|b", "")) + `]},{"type":"tableHeader","content":[]}]},{"type":"tableRow","content":[{"type":"tableCell","content":[` + paragraph(text("c", "")) + `]},{"type":"tableCell","content":[` + paragraph(text("d", "")) + `]}]}]}`,
			"| a¦b |  |\n|---|---|\n| c | d |"},
		{"", ""},
	} {
		p, err := parse([]byte(`{"type":"doc","version":1,"content":[` + strings.ReplaceAll(c[0], "}{", "},{") + `]}`))
		if err != nil {
			t.Fatal(c[0], err)
		}
		equal(t, c[0], document(p), c[1])
	}
	deep := strings.Repeat(`{"type":"blockquote","content":[`, 2000) + paragraph(text("a", "")) + strings.Repeat(`]}`, 2000)
	p, err := parse([]byte(`{"content":[` + deep + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "very deep", document(p), "")
}

func TestJira(t *testing.T) {
	people := func(u value) (string, error) {
		if u.at("accountId").any == "ada" {
			return "@_**Ada Bello|9**", nil
		}
		return "", nil
	}
	named := func(name string) (string, error) {
		return map[string]string{"ada": "@_**Ada Bello|9**"}[name], nil
	}
	const kim, ada = `{"accountId":"kim","displayName":"Kim Park"}`, `{"accountId":"ada","displayName":"Ada"}`
	issue := func(more string) string {
		return `"issue":{"key":"DEMO-1","self":"https://issues.example.com/rest/api/3/issue/7","fields":{"summary":"It's slow!"` + more + `}}`
	}
	comment := func(author, body, more string) string {
		return `"comment":{"author":` + author + `,"body":` + body + more + `},` + issue("")
	}
	changed := func(items string) string {
		return `"user":` + kim + `,` + issue(`,"assignee":`+ada) + `,"changelog":{"items":[` + items + `]}`
	}
	const link = "[DEMO-1: It's slow!](https://issues.example.com/browse/DEMO-1)"
	status := `{"field":"status","fromString":"To Do","toString":"Done"}`
	labels := `{"field":"labels","fromString":"","toString":"x"}`
	some := []string{"status", "assignee"}
	for _, c := range []struct {
		event, body string
		fields      []string
		want        string
	}{
		{"jira:issue_created", `"user":` + kim + `,` + issue(`,"priority":{"name":"High"},"assignee":`+ada), nil, "Kim Park created " + link + " with high priority (assigned to @_**Ada Bello|9**)."},
		{"jira:issue_created", issue(`,"priority":null`), nil, "Someone created " + link + "."},
		{"jira:issue_created", `"user":` + kim + `,` + issue(`,"security":{"id":"1"}`), nil, ""},
		{"jira:issue_deleted", `"user":` + ada + `,` + issue(""), nil, "@_**Ada Bello|9** deleted " + link},
		{"jira:issue_updated", changed(status + "," + labels), nil, "Kim Park updated " + link + " (assigned to @_**Ada Bello|9**):\n\n* Changed status from **To Do** to **Done**\n* Changed labels to **x**\n"},
		{"jira:issue_updated", changed(status + "," + labels), some, "Kim Park updated " + link + " (assigned to @_**Ada Bello|9**):\n\n* Changed status from **To Do** to **Done**\n"},
		{"jira:issue_updated", changed(labels), some, ""},
		{"jira:issue_updated", changed(`{"field":"assignee","fromString":"Kim Park","toString":"Ada"},{"field":"duedate","fromString":"2027-01-01","toString":null},{"field":"description","fromString":"a\nb","toString":"c"}`), nil,
			"Kim Park updated " + link + " (assigned to @_**Ada Bello|9**):\n\n* Changed assignee from **Kim Park** to @_**Ada Bello|9**\n* Changed duedate from **2027-01-01** to nothing\n* Changed description\n"},
		{"comment_created", comment(kim, `"*Hi* [~ada], [~bo]: {{x}} [a|https://example.com] [https://example.com/b]"`, ""), nil,
			"Kim Park commented on " + link + "\n``` quote\n**Hi** @_**Ada Bello|9**, **bo**: `x` [a](https://example.com) [https://example.com/b](https://example.com/b)\n```"},
		{"comment_created", comment(kim, `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hi"}]}]}`, ""), nil, "Kim Park commented on " + link + "\n``` quote\nHi\n```"},
		{"comment_created", comment(kim, `"Secret"`, `,"visibility":{"type":"role","value":"Administrators"}`), nil, ""},
		{"comment_created", comment(kim, `"Internal"`, `,"jsdPublic":false`), nil, ""},
		{"comment_created", comment(kim, `"{code}a * b * c; values[i]{code} and {noformat}*x*{noformat} *y*"`, `,"jsdPublic":true`), nil,
			"Kim Park commented on " + link + "\n``` quote\n~~~\na * b * c; values[i]\n~~~ and ~~~\n*x*\n~~~ **y**\n```"},
		{"comment_updated", comment(kim, `"Hi"`, `,"updateAuthor":`+ada), nil, "@_**Ada Bello|9** updated a comment by Kim Park on " + link + "\n``` quote\nHi\n```"},
		{"comment_updated", comment(`{"displayName":"Kim"}`, `"Hi"`, `,"updateAuthor":{"displayName":"Ada"}`), nil, "Ada updated a comment by Kim on " + link + "\n``` quote\nHi\n```"},
		{"comment_created", comment(kim, `"{code}a\n~~~\n*b*{code}"`, ""), nil, "Kim Park commented on " + link + "\n``` quote\n~~~~\na\n~~~\n*b*\n~~~~\n```"},
		{"comment_updated", comment(kim, `"Hi"`, `,"updateAuthor":`+kim), nil, "Kim Park updated their comment on " + link + "\n``` quote\nHi\n```"},
		{"comment_updated", comment(kim, `"Hi"`, ""), nil, "Kim Park updated their comment on " + link + "\n``` quote\nHi\n```"},
		{"comment_deleted", comment(kim, `"Hi"`, ""), nil, "Kim Park deleted their comment on " + link + "\n``` quote\n~~Hi~~\n```"},
		{"comment_deleted", `"user":` + ada + `,` + comment(kim, `"Hi"`, ""), nil, "@_**Ada Bello|9** deleted a comment by Kim Park on " + link + "\n``` quote\n~~Hi~~\n```"},
		{"sprint_started", `"user":` + ada + `,"sprint":{"name":"Week 1","goal":"Ship it","self":"https://issues.example.com/rest/agile/1.0/sprint/3"}`, nil, "@_**Ada Bello|9** started the sprint **Week 1**.\n``` quote\nShip it\n```"},
		{"sprint_closed", `"sprint":{"name":"Week 1","goal":"Ship it"}`, nil, "Someone completed the sprint **Week 1**."},
	} {
		p, err := parse([]byte(`{` + c.body + `}`))
		if err != nil {
			t.Fatal(c.body, err)
		}
		said, err := jiraEvent{p: p, fields: c.fields, person: people, named: named}.report(c.event)
		if err != nil {
			t.Fatal(c.event, err)
		}
		equal(t, c.event+" "+c.body, said.text, c.want)
	}
}

func TestRecords(t *testing.T) {
	const at = "https://issues.example.com/rest/api/"
	for issue, want := range map[string]string{
		`{"id":"7","self":"` + at + `2/issue/7"`: "https://issues.example.com 7",
		`{"id":7,"self":"` + at + `3/issue/7"`:   "https://issues.example.com 7",
		`{"id":"","self":"` + at + `3/issue/7"`:  "https://issues.example.com DEMO-1",
		`{"self":"` + at + `3/issue/7"`:          "https://issues.example.com DEMO-1",
		`{"id":"7"`:                              "DEMO-1",
	} {
		p, err := parse([]byte(`{"issue":` + issue + `,"key":"DEMO-1","fields":{"summary":"x"}}}`))
		if err != nil {
			t.Fatal(err)
		}
		said, err := jiraEvent{p: p}.report("jira:issue_created")
		if err != nil {
			t.Fatal(err)
		}
		equal(t, issue, said.record, want)
	}
}
