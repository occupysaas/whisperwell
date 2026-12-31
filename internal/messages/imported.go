package messages

import (
	"encoding/json"
	"fmt"
)

// ImportedPoll reads a submessage from Zulip: a poll if it's the first of its message, and
// then a change to it. It returns what the table submessages has.
func ImportedPoll(sender int64, content string, first bool) (kind, key, text string, err error) {
	if first {
		var in struct {
			Kind string `json:"widget_type"`
			Data poll   `json:"extra_data"`
		}
		if json.Unmarshal([]byte(content), &in) != nil || in.Kind != "poll" || len(in.Data.Options) > maxOptionNumber+1 {
			return "", "", "", fmt.Errorf("not a poll")
		}
		text, err = in.Data.start()
		return "poll", "", text, err
	}
	c, err := readPollChange(content)
	if err != nil {
		return "", "", "", err
	}
	if c.kind == "new_option" {
		c.key = fmt.Sprintf("%d,%d", sender, c.number)
	}
	text, err = c.json()
	return c.kind, c.key, text, err
}
