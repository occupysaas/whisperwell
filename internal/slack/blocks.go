package slack

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/occupysaas/whisperwell/internal/messages"
	"github.com/occupysaas/whisperwell/internal/mrkdwn"
)

const (
	mostBlocks   = 50  // in a message
	mostElements = 25  // in one block of controls
	mostOptions  = 100 // in a list, and fewer where all of them are in view
	mostInView   = 10
)

type words struct{ Text string }

type rawOption struct {
	Text        words
	Description words
	Value       string
	URL         string
}

type rawElement struct {
	Type        string
	ActionID    string `json:"action_id"`
	Text        words
	Placeholder words
	Label       string `json:"accessibility_label"`
	Value       string
	URL         string
	Style       string
	Options     []rawOption
	Groups      []struct {
		Label   words
		Options []rawOption
	} `json:"option_groups"`
	Option        *rawOption  `json:"initial_option"`
	Chosen        []rawOption `json:"initial_options"`
	User          string      `json:"initial_user"`
	Users         []string    `json:"initial_users"`
	Channel       string      `json:"initial_channel"`
	Channels      []string    `json:"initial_channels"`
	Conversation  string      `json:"initial_conversation"`
	Conversations []string    `json:"initial_conversations"`
	Date          string      `json:"initial_date"`
	Time          string      `json:"initial_time"`
	Most          int         `json:"max_selected_items"`
	Confirm       *struct {
		Title, Text, Confirm, Deny words
		Style                      string
	}
}

// controlKinds are the kinds of controls that there are. Those with a list say how many options it can have.
var controlKinds = map[string]int{
	"button": 0, "overflow": 5, "static_select": mostOptions, "multi_static_select": mostOptions, "checkboxes": mostInView, "radio_buttons": mostInView,
	"users_select": 0, "multi_users_select": 0, "channels_select": 0, "multi_channels_select": 0, "conversations_select": 0, "multi_conversations_select": 0,
	"external_select": 0, "multi_external_select": 0, "datepicker": 0, "timepicker": 0,
}

func wrongBlock(format string, args ...any) error {
	return failure{"invalid_blocks", fmt.Sprintf(format, args...)}
}

// readParts reads the blocks of a message, with texts in Slack's format. Without controls there are no parts, as the text
// says it all. Kinds of controls that aren't there are in lost.
func readParts(blocks string) (parts []messages.Part, named string, lost []string, err error) {
	var raw []json.RawMessage
	if blocks == "" {
		return nil, "", nil, nil
	}
	if json.Unmarshal([]byte(blocks), &raw) != nil {
		return nil, "", nil, wrongBlock("blocks isn't a list")
	}
	if len(raw) > mostBlocks {
		return nil, "", nil, wrongBlock("there are more than %d blocks", mostBlocks)
	}
	seen, any := map[string]bool{}, false
	for i, data := range raw {
		var b struct {
			Type      string
			ID        string `json:"block_id"`
			Elements  []json.RawMessage
			Accessory json.RawMessage
		}
		var shown mrkdwn.Block
		if json.Unmarshal(data, &b) != nil || json.Unmarshal(data, &shown) != nil {
			return nil, "", nil, wrongBlock("block %d has parts of the wrong kind", i+1)
		}
		if b.ID == "" {
			b.ID = rand.Text()[:8]
			whole := map[string]json.RawMessage{}
			_ = json.Unmarshal(data, &whole) // it just was an object
			whole["block_id"], _ = json.Marshal(b.ID)
			raw[i], _ = json.Marshal(whole)
		}
		if utf8.RuneCountInString(b.ID) > 255 || seen[b.ID] {
			return nil, "", nil, wrongBlock("the block_id of block %d is too long or not the only one", i+1)
		}
		seen[b.ID] = true
		if text := (&mrkdwn.Message{Blocks: []mrkdwn.Block{shown}}).Whole(); text != "" {
			if last := len(parts) - 1; last >= 0 && parts[last].Controls == nil {
				parts[last].Text += "\n\n" + text
			} else {
				parts = append(parts, messages.Part{Text: text})
			}
		}
		var elements []json.RawMessage
		switch {
		case b.Type == "actions":
			if elements = b.Elements; len(elements) == 0 || len(elements) > mostElements {
				return nil, "", nil, wrongBlock("block %d needs 1 to %d elements", i+1, mostElements)
			}
		case b.Type == "section" && len(b.Accessory) > 0 && string(b.Accessory) != "null":
			elements = []json.RawMessage{b.Accessory}
		}
		var controls []messages.Control
		actions := map[string]bool{}
		for _, data := range elements {
			var e rawElement
			if json.Unmarshal(data, &e) != nil {
				return nil, "", nil, wrongBlock("block %d has an element with parts of the wrong kind", i+1)
			}
			if _, ok := controlKinds[e.Type]; !ok {
				if !slices.Contains(lost, e.Type) && len(lost) < 20 {
					lost = append(lost, e.Type)
				}
				continue
			}
			one, err := e.control(b.ID)
			if err != nil {
				return nil, "", nil, wrongBlock("block %d: %s", i+1, err)
			}
			if actions[one.Action] {
				return nil, "", nil, wrongBlock("block %d has the action_id %q twice", i+1, one.Action)
			}
			actions[one.Action] = true
			controls = append(controls, one)
		}
		if controls != nil {
			any = true
			parts = append(parts, messages.Part{Controls: controls})
		}
	}
	if !any {
		return nil, "", lost, nil
	}
	whole, err := json.Marshal(raw)
	return parts, string(whole), lost, err
}

// webAddress says whether a button may open this. Others, such as javascript:, could do harm.
func webAddress(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && len(s) <= 3000
}

func (e rawElement) control(block string) (messages.Control, error) {
	c := messages.Control{Kind: e.Type, Block: block, Action: e.ActionID, Text: e.Text.Text, Label: e.Label, Value: e.Value, URL: e.URL, Style: e.Style, Most: e.Most}
	if c.Action == "" {
		c.Action = rand.Text()[:8]
	}
	if c.Style != "primary" && c.Style != "danger" {
		c.Style = ""
	}
	tooLong := func(s string, most int) bool { return utf8.RuneCountInString(s) > most }
	switch {
	case tooLong(c.Action, 255):
		return c, fmt.Errorf("an action_id is longer than 255 characters")
	case tooLong(c.Label, 75):
		return c, fmt.Errorf("an accessibility_label is longer than 75 characters")
	case c.Kind == "button" && (strings.TrimSpace(c.Text) == "" || tooLong(c.Text, 75)):
		return c, fmt.Errorf("a button needs a text of 1 to 75 characters")
	case tooLong(c.Value, 2000):
		return c, fmt.Errorf("a value is longer than 2000 characters")
	case c.URL != "" && !webAddress(c.URL):
		return c, fmt.Errorf("the url of a button has to begin with https:// or http://")
	case c.Most < 0:
		return c, fmt.Errorf("max_selected_items is less than 1")
	}
	if c.Kind != "button" {
		c.Text, c.Value, c.URL, c.Style = e.Placeholder.Text, "", "", ""
		if tooLong(c.Text, 150) {
			return c, fmt.Errorf("a placeholder is longer than 150 characters")
		}
	}
	if most := controlKinds[c.Kind]; most > 0 {
		if err := e.options(&c, most); err != nil {
			return c, err
		}
	}
	e.chosen(&c)
	if e.Confirm != nil {
		c.Confirm = &messages.Confirm{Title: e.Confirm.Title.Text, Text: e.Confirm.Text.Text, Yes: e.Confirm.Confirm.Text, No: e.Confirm.Deny.Text}
		if e.Confirm.Style == "danger" {
			c.Confirm.Style = "danger"
		}
		if tooLong(c.Confirm.Title, 100) || tooLong(c.Confirm.Text, 300) || tooLong(c.Confirm.Yes, 30) || tooLong(c.Confirm.No, 30) || strings.TrimSpace(c.Confirm.Text+c.Confirm.Title) == "" {
			return c, fmt.Errorf("a confirm has no text or one that is too long")
		}
	}
	return c, nil
}

func (e rawElement) options(c *messages.Control, most int) error {
	values := map[string]bool{}
	add := func(all []rawOption, group string) error {
		for _, o := range all {
			one := messages.Option{Text: o.Text.Text, Hint: o.Description.Text, Value: o.Value, Group: group}
			if c.Kind == "overflow" && o.URL != "" {
				if !webAddress(o.URL) {
					return fmt.Errorf("the url of an option has to begin with https:// or http://")
				}
				one.URL = o.URL
			}
			if strings.TrimSpace(one.Text) == "" || one.Value == "" || utf8.RuneCountInString(one.Value) > 150 || utf8.RuneCountInString(one.Text) > 300 {
				return fmt.Errorf("an option needs a text and a value of up to 150 characters")
			}
			if values[one.Value] {
				return fmt.Errorf("two options have the value %q", one.Value)
			}
			values[one.Value] = true
			c.Options = append(c.Options, one)
		}
		return nil
	}
	if err := add(e.Options, ""); err != nil {
		return err
	}
	for _, g := range e.Groups {
		if err := add(g.Options, g.Label.Text); err != nil {
			return err
		}
	}
	if len(c.Options) == 0 || len(c.Options) > most {
		return fmt.Errorf("%s needs 1 to %d options", c.Kind, most)
	}
	return nil
}

// chosen takes what is chosen from the start, if it can be.
func (e rawElement) chosen(c *messages.Control) {
	var all []string
	kind := Kind(0)
	switch c.Kind {
	case "static_select", "radio_buttons", "external_select":
		if e.Option != nil {
			all = []string{e.Option.Value}
		}
	case "multi_static_select", "checkboxes", "multi_external_select":
		for _, o := range e.Chosen {
			all = append(all, o.Value)
		}
	case "users_select":
		kind, all = Person, []string{e.User}
	case "multi_users_select":
		kind, all = Person, e.Users
	case "channels_select":
		kind, all = Channel, []string{e.Channel}
	case "multi_channels_select":
		kind, all = Channel, e.Channels
	case "conversations_select":
		kind, all = Channel, []string{e.Conversation}
	case "multi_conversations_select":
		kind, all = Channel, e.Conversations
	case "datepicker":
		all = []string{e.Date}
	case "timepicker":
		all = []string{e.Time}
	}
	for _, one := range all {
		if kind != 0 {
			if k, n, ok := ReadID(one); ok && k == kind {
				one = num(n) // the page knows them by our numbers
			} else {
				continue
			}
		}
		known := c.Options == nil || slices.ContainsFunc(c.Options, func(o messages.Option) bool { return o.Value == one })
		if one != "" && known && !slices.Contains(c.Chosen, one) {
			c.Chosen = append(c.Chosen, one)
		}
	}
}
