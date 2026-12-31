package messages

import (
	"reflect"
	"testing"
)

func TestReadPoll(t *testing.T) {
	for text, want := range map[string]*poll{
		"/poll":                             {"", []string{}},
		"/poll Lunch?":                      {"Lunch?", []string{}},
		"/poll  Lunch? \n* Soup\n-Rice\n\n": {"Lunch?", []string{"Soup", "Rice"}},
		"/poll\nSoup\r\n  - Rice":           {"", []string{"Soup", "Rice"}},
		"/poll \nSoup":                      {"", []string{"Soup"}},
		"/poll\u00a0Tea\u2028Green":         {"Tea", []string{"Green"}},
		"/poll x\n- - Dash\n**Bold**":       {"x", []string{"- Dash", "*Bold**"}}, // as in Zulip
		"/poll x\n-\n*":                     {"x", []string{}},
		"/polls Lunch?":                     nil,
		" /poll Lunch?":                     nil,
		"/pol":                              nil,
		"Vote: /poll":                       nil,
	} {
		if got := readPoll(text); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %+v, want %+v", text, got, want)
		}
	}
	start, err := (&poll{Question: `"<b>"?`, Options: []string{"é", "\u2028"}}).start()
	if want := `{"widget_type": "poll", "extra_data": {"question": "\"<b>\"?", "options": ["é", "\u2028"]}}`; err != nil || start != want {
		t.Errorf("%s, want %s (%v)", start, want, err)
	}
}

func TestReadPollChange(t *testing.T) {
	for content, want := range map[string]string{
		`{`:                                   "Invalid json for submessage",
		`[]`:                                  "poll data is not a dict",
		`null`:                                "poll data is not a dict",
		`{}`:                                  "type key is missing from poll data",
		`{"type":1}`:                          `poll data["type"] is not a string`,
		`{"type":"dance"}`:                    "Unknown type for poll data: dance",
		`{"type":"vote","key":"canned,0"}`:    "vote key is missing from poll data",
		`{"type":"vote","key":"a","vote":2}`:  `Invalid poll data["vote"]`,
		`{"type":"vote","key":"a","vote":1}`:  "",
		`{"type":"vote","key":"a","vote":-1}`: "",
		`{"type":"vote","key":"a","vote":1,"x":1}`:      "Unexpected arguments: x",
		`{"type":"new_option","option":"a","idx":-1}`:   `poll data["idx"] is too small`,
		`{"type":"new_option","option":"a","idx":1001}`: `poll data["idx"] is too large`,
		`{"type":"new_option","option":"a","idx":"1"}`:  `poll data["idx"] is not an integer`,
		`{"type":"new_option","option":" ","idx":1}`:    "A question or an option can't be empty.",
		`{"type":"question","question":"a\u0000"}`:      "Message must not contain null bytes",
		`{"type":"question","question":"Where to?"}`:    "",
	} {
		_, err := readPollChange(content)
		if got := ""; err != nil {
			if got = err.Error(); got != want {
				t.Errorf("%s: %s, want %s", content, got, want)
			}
		} else if want != "" {
			t.Errorf("%s: no error, want %s", content, want)
		}
	}
}
