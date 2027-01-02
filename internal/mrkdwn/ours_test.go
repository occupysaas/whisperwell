package mrkdwn

import "testing"

func TestOurs(t *testing.T) {
	o := Ours{Site: "https://chat.example.com",
		Person:  func(n int64, name string) (string, bool) { return "U1", n == 1 || name == "Ada Bello" },
		Channel: func(_ int64, name string) (string, bool) { return "C1", name == "general" }}
	for ours, want := range map[string]string{
		"**Done**, *maybe*, ~~no~~ & <b>":                   "*Done*, _maybe_, ~no~ &amp; &lt;b&gt;",
		"@**Ada Bello|1** @_**Ada Bello** @**Nobody**":      "<@U1> <@U1> @Nobody",
		"@**all** see #**general** #**general>Tea** #**x**": "<!channel> see <#C1|general> <#C1|general> &gt; Tea #x",
		"[a|b](https://example.com/?a=1&b=2)":               "<https://example.com/?a=1&amp;b=2|a¦b>",
		"[plan.pdf](/user_uploads/1/plan.pdf)":              "<https://chat.example.com/user_uploads/1/plan.pdf|plan.pdf>",
		"see https://example.com/a_b_c.":                    "see <https://example.com/a_b_c>.",
		"`a **b** <c>`":                                     "`a **b** &lt;c&gt;`",
		"x\n```go\na := *b\n```\ny":                         "x\n```\na := *b\n```\ny",
		"# Title **x**\n* one\n- two":                       "*Title x*\n• one\n• two",
		"2 * 3 * 4 and a*b*c":                               "2 * 3 * 4 and a*b*c",
		"***both***":                                        "_*both*_",
		":dog: :no_such:":                                   ":dog2: :no_such:",
		AnswerTo("channel/1/topic/", 5) + "yes":             "yes",
		"[broken](":                                         "[broken](",
	} {
		if got := o.Slack(ours); got != want {
			t.Errorf("%q\n got %q\nwant %q", ours, got, want)
		}
	}
}
