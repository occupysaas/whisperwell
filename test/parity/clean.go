package parity

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// names gives identifiers their names in a case. Each name has one identifier
// and each identifier one name.
type names struct {
	byID   map[string]string // "person 9" → "Mei"
	byName map[string]string // "Mei" → "9"
	times  map[string]string // when each message was sent
}

func newNames() *names {
	return &names{byID: map[string]string{}, byName: map[string]string{}, times: map[string]string{}}
}

func (n *names) add(kind string, id int64, name string) error {
	key := fmt.Sprint(kind, " ", id)
	if old, ok := n.byID[key]; ok && old != name {
		return fmt.Errorf("%s is called %q and %q", key, old, name)
	}
	if old, ok := n.byName[name]; ok && old != fmt.Sprint(id) {
		return fmt.Errorf("%q is %s and %d", name, old, id)
	}
	n.byID[key], n.byName[name] = name, fmt.Sprint(id)
	return nil
}

// sameTime checks that a message has the same time wherever it is.
func (n *names) sameTime(message map[string]any) error {
	sent, ok := message["timestamp"]
	id := message["message_id"]
	if _, ok := message["sender_id"]; ok && id == nil {
		id = message["id"]
	}
	name, known := n.byID[fmt.Sprint("message ", id)]
	if !ok || !known {
		return nil
	}
	if old, ok := n.times[name]; ok && old != fmt.Sprint(sent) {
		return fmt.Errorf("%s was sent at %s and at %v", name, old, sent)
	}
	n.times[name] = fmt.Sprint(sent)
	return nil
}

// nameConversation calls the place of a message by its channel or people, unless the
// case has a name for it. So one place has one number, and the other way round.
func (n *names) nameConversation(message map[string]any) error {
	id, err := strconv.ParseInt(fmt.Sprint(message["recipient_id"]), 10, 64)
	if _, known := n.byID[fmt.Sprint("conversation ", id)]; err != nil || known {
		return nil
	}
	switch to := message["display_recipient"].(type) {
	case string:
		return n.add("conversation", id, "in "+to)
	case []any:
		people := []string{}
		for _, one := range to {
			person, _ := one.(map[string]any)
			people = append(people, n.byID[fmt.Sprint("person ", person["id"])])
		}
		slices.Sort(people)
		return n.add("conversation", id, "of "+strings.Join(people, ", "))
	}
	return nil
}

// nameSubmessage calls a poll, or a change to it, by its sender, message and content.
func (n *names) nameSubmessage(value map[string]any) error {
	if value["msg_type"] == nil {
		return nil
	}
	number := value["submessage_id"]
	if number == nil {
		number = value["id"]
	}
	id, err := strconv.ParseInt(fmt.Sprint(number), 10, 64)
	if err != nil {
		return err
	}
	return n.add("submessage", id, fmt.Sprintf("%s on %s: %v", n.byID[fmt.Sprint("person ", value["sender_id"])], n.byID[fmt.Sprint("message ", value["message_id"])], value["content"]))
}

func (n *names) id(name string) (string, bool) {
	id, ok := n.byName[name]
	return id, ok
}

// identifiers says which values in answers identify something, by the end of
// their place. The longest end that fits counts.
var identifiers = map[string]string{
	"user_id":                "person",
	"sender_id":              "person",
	"display_recipient[].id": "person",
	"muted_users[].id":       "person",
	"message.id":             "message",
	"submessages[].id":       "submessage",
	"submessage_id":          "submessage",
	"message_id":             "message",
	"messages[].id":          "message",
	"recipient_id":           "conversation",
	"max_id":                 "message",
	"anchor":                 "message",

	"linkifiers[].id":            "linkifier",
	"realm_linkifiers[].id":      "linkifier",
	"custom_fields[].id":         "field",
	"custom_profile_fields[].id": "field",
	"fields[].id":                "field",
	"custom_profile_field.id":    "field",
	"user_groups[].id":           "group",
	"group_id":                   "group",
	"creator_id":                 "person",
	"author_id":                  "person",
	"members[]":                  "person",
	"direct_members[]":           "person",
	"subgroups[]":                "group",
	"direct_subgroups[]":         "group",
	"direct_subgroup_ids[]":      "group",
	"supergroup_ids[]":           "group",
	"can_add_members_group":      "group",
	"can_join_group":             "group",
	"can_leave_group":            "group",
	"can_manage_group":           "group",
	"can_mention_group":          "group",
	"can_remove_members_group":   "group",

	"stream_id":                              "channel",
	"recipient.channel_id":                   "channel",
	"draft_id":                               "draft",
	"drafts[].id":                            "draft",
	"draft.id":                               "draft",
	"ids[]":                                  "draft",
	"drafts[].to[]":                          "person",
	"drafts[].to[channel]":                   "channel",
	"draft.to[]":                             "person",
	"draft.to[channel]":                      "channel",
	"reminder_id":                            "reminder",
	"reminder_target_message_id":             "message",
	"reminders[].to[]":                       "person",
	"scheduled_message_id":                   "scheduled",
	"scheduled_messages[].to":                "channel",
	"scheduled_message.to":                   "channel",
	"scheduled_messages[].to[]":              "person",
	"scheduled_message.to[]":                 "person",
	"prev_stream":                            "channel",
	"message_history[].stream":               "channel",
	"edit_history[].stream":                  "channel",
	"folder_id":                              "folder",
	"channel_folder_id":                      "folder",
	"channel_folders[].id":                   "folder",
	"subscribed_channel_ids[]":               "channel",
	"subscribers[]":                          "person",
	"can_add_subscribers_group":              "group",
	"can_add_custom_emoji_group":             "group",
	"can_administer_channel_group":           "group",
	"can_create_topic_group":                 "group",
	"can_delete_any_message_group":           "group",
	"can_delete_own_message_group":           "group",
	"can_move_messages_out_of_channel_group": "group",
	"can_move_messages_within_channel_group": "group",
	"can_remove_subscribers_group":           "group",
	"can_resolve_topics_group":               "group",
	"can_send_message_group":                 "group",
	"can_subscribe_group":                    "group",

	"stream_ids[]":            "channel",
	"default_streams[]":       "channel",
	"realm_default_streams[]": "channel",
	"user_ids[]":              "person",
	"channel_folder.id":       "folder",
	"events[].order[]":        "folder",

	"bot_owner_id":                              "person",
	"realm_can_add_subscribers_group":           "group",
	"realm_can_add_custom_emoji_group":          "group",
	"realm_can_create_bots_group":               "group",
	"realm_can_create_write_only_bots_group":    "group",
	"realm_can_create_groups":                   "group",
	"realm_can_create_private_channel_group":    "group",
	"realm_can_create_public_channel_group":     "group",
	"realm_can_invite_users_group":              "group",
	"realm_can_manage_all_groups":               "group",
	"realm_can_set_delete_message_policy_group": "group",
	"realm_can_set_topics_policy_group":         "group",
	"realm_create_multiuse_invite_group":        "group",
	"realm_direct_message_initiator_group":      "group",
	"realm_direct_message_permission_group":     "group",
	"realm_can_access_all_users_group":          "group",
	"group.id":                                  "group",
	"realm_user_groups[].id":                    "group",

	"other_user_id":        "person",
	"unread_message_ids[]": "message",
	"mentions[]":           "message",
	"starred_messages[]":   "message",
	"first_processed_id":   "message",
	"last_processed_id":    "message",
	"messages[]":           "message",
	"ignored_because_not_subscribed_channels[]": "channel",

	"invites[].id":       "invitation",
	"invited_by_user_id": "person",

	"attachments[].id": "attachment",
	"attachment.id":    "attachment",
	"message_ids[]":    "message",
}

// created says what the id at the top of an answer is.
var created = map[string]string{
	"POST /api/v1/realm/filters":        "linkifier",
	"POST /api/v1/realm/profile_fields": "field",
	"POST /api/v1/messages":             "message",
	"POST /api/v1/channels/create":      "channel",
}

// counters only say what comes before what. Zulip counts within a queue, and we within
// the whole log.
var counters = []string{"last_event_id", "events[].id", "presence_last_update_id"}

// when says what is true of a time.
type when int

const (
	during when = iota // it's within the case
	before             // it's before the case, or at its start
	later              // it's after the case
	recent             // it's within a year
)

// times are the values that are times in seconds.
var times = map[string]when{
	"active_timestamp": recent, "idle_timestamp": during,
	"timestamp":         during,
	"server_timestamp":  during,
	"server_generation": before,
	"date_joined":       before,
	"date_created":      during,
	"last_updated":      during, // what someone set for a topic
	"muted_topics[][]":  during,
	// The first channel is older than the case.
	"stream.date_created":             recent,
	"streams[].date_created":          recent,
	"subscriptions[].date_created":    recent,
	"unsubscribed[].date_created":     recent,
	"never_subscribed[].date_created": recent,
	"invited":                         during,
	"expiry_date":                     later,
	"create_time":                     during,
	"edit_timestamp":                  during,
	"last_edit_timestamp":             during,
	"last_moved_timestamp":            during,
}

// secrets have to have one of these forms.
var secrets = map[string]*regexp.Regexp{
	"queue_id": regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$|^\d+:\d+$|^[A-Za-z0-9]{16,}$`),
	"api_key":  regexp.MustCompile(`^[A-Za-z0-9_-]{32,}$`),
	// Of a bot that answers from another server. Empty where we don't show it.
	"token":          regexp.MustCompile(`^[A-Za-z0-9_-]{32,}$`),
	"signing_secret": regexp.MustCompile(`^whsec_[A-Za-z0-9+/]{32}$`),
	// The page of an invitation. Zulip has the secret in the path.
	"invite_link": regexp.MustCompile(`^https?://[^/]+/join(/|#)[A-Za-z0-9]{20,}/?$`),
	"link_url":    regexp.MustCompile(`^https?://[^/]+/join(/|#)[A-Za-z0-9]{20,}/?$`),
}

// sets are lists whose order means nothing.
var sets = []string{"allowed_methods", "members", "subgroups", "direct_members", "direct_subgroups", "direct_subgroup_ids", "supergroup_ids", "errors", "invites", "subscribers", "subscribed_channel_ids", "removed", "not_removed", "user_ids", "stream_ids", "realm_users", "realm_non_active_users", "realm_bots", "default_streams", "realm_default_streams", "pms", "huddles", "user_topics", "ignored_because_not_subscribed_channels", "export_consents"}

// ours are fields that only Whisperwell has.
var ours = []string{"whisperwell_version"}

// unordered says whether a profile field still has its number as its order.
func unordered(field map[string]any) bool {
	return fmt.Sprint(field["id"]) == fmt.Sprint(field["order"])
}

func number(value any) int {
	n, _ := strconv.Atoi(fmt.Sprint(value))
	return n
}

// rule finds the entry of a table for a place such as events[].message.id.
func rule[T any](table map[string]T, at string) (T, bool) {
	best := ""
	for end := range table {
		if (at == end || strings.HasSuffix(at, "."+end)) && len(end) > len(best) {
			best = end
		}
	}
	value, ok := table[best]
	return value, ok
}

// cleaner replaces what is different each time.
type cleaner struct {
	names        *names
	org          *Organization
	began, ended time.Time
	request      string
}

func (c cleaner) step(s Step) (Step, error) {
	c.request = s.Request
	body, err := c.value("", s.Body)
	if err != nil {
		return s, err
	}
	s.Body = body
	// The address of a file is random, including in the request that sends it on.
	s.Request = hideFiles(s.Request)
	if s.Values != nil {
		values := maps.Clone(s.Values)
		for name, value := range values {
			values[name] = hideFiles(value)
		}
		s.Values = values
	}
	if len(s.Headers) == 0 {
		s.Headers = nil
	}
	return s, nil
}

func (c cleaner) value(at string, value any) (any, error) {
	switch value := value.(type) {
	case map[string]any:
		if err := c.names.sameTime(value); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if err := c.names.nameConversation(value); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		// Emoji IDs are strings. The list uses them as keys too.
		if at == "emoji" || at == "realm_emoji" || at == "events[].realm_emoji" {
			named := map[string]any{}
			for id, item := range value {
				entry, ok := item.(map[string]any)
				if !ok || entry["id"] != id {
					return nil, fmt.Errorf("%s: wrong emoji ID", at)
				}
				name, ok := entry["name"].(string)
				if !ok || named[name] != nil {
					return nil, fmt.Errorf("%s: expected distinct emoji names", at)
				}
				named[name] = entry
			}
			value = named
		}
		if id, ok := value["id"].(string); ok && value["source_url"] != nil && value["deactivated"] != nil {
			n, err := strconv.ParseInt(id, 10, 64)
			if err != nil {
				return nil, err
			}
			name := "emoji " + fmt.Sprint(value["name"])
			if err := c.names.add("emoji", n, name); err != nil {
				return nil, err
			}
			value = maps.Clone(value)
			value["id"] = name
			value["source_url"] = "emoji picture"
		}
		if err := c.names.nameSubmessage(value); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if id, ok := value["emoji_id"].(string); ok && value["type"] == "realm_emoji" {
			name, known := c.names.byID["emoji "+id]
			if !known {
				return nil, fmt.Errorf("unknown emoji %s", id)
			}
			value = maps.Clone(value)
			value["emoji_id"] = name
		}
		out := map[string]any{}
		for _, name := range slices.Sorted(maps.Keys(value)) {
			if slices.Contains(ours, name) {
				continue
			}
			place := name
			if at != "" {
				place = at + "." + name
			}
			if property, ok := value["property"].(string); ok && name == "value" && (strings.HasPrefix(property, "can_") || property == "folder_id") {
				place = at + "." + property // the value of an event is what the property is
			}
			if place == "events[].channel_folder" && !moved(value[name]) {
				value[name].(map[string]any)["order"] = "as it was made"
			}
			if to, ok := value[name].([]any); ok && name == "to" && value["type"] == "stream" && len(to) == 1 {
				// A draft has a list also for its channel.
				channel, err := c.value(place+"[channel]", to[0])
				if err != nil {
					return nil, err
				}
				out[name] = []any{channel}
				continue
			}
			clean, err := c.value(place, value[name])
			if err != nil {
				return nil, err
			}
			if (at == "presences" || at == "events[].presences") && strings.Contains(name, "@") {
				address, err := c.text("email", name)
				if err != nil {
					return nil, err
				}
				name = address.(string)
			} else if at == "presences" || at == "user_status" || at == "events[].presences" || at == "subscribed" || at == "already_subscribed" {
				// The keys are people.
				who, ok := c.names.byID["person "+name]
				if !ok {
					return nil, fmt.Errorf("%s: person %s has no name in this case", at, name)
				}
				name = "person " + who
				if list, ok := clean.([]any); ok {
					// Zulip keeps the channels in a set, so their order is by chance.
					slices.SortFunc(list, func(a, b any) int { return strings.Compare(text(a), text(b)) })
				}
			}
			if at == "profile_data" || strings.HasSuffix(at, ".profile_data") {
				// The keys are fields.
				field, ok := c.names.byID["field "+name]
				if !ok {
					return nil, fmt.Errorf("%s: field %s has no name in this case", at, name)
				}
				name = "field " + field
			}
			if at == "messages" || strings.HasSuffix(at, "message_details") {
				// The keys are messages.
				message, ok := c.names.byID["message "+name]
				if !ok {
					return nil, fmt.Errorf("%s: message %s has no name in this case", at, name)
				}
				name = "message " + message
			}
			if name == "user_ids_string" {
				people := []string{}
				for _, id := range strings.Split(fmt.Sprint(clean), ",") {
					people = append(people, c.names.byID["person "+id])
				}
				slices.Sort(people)
				clean = "of " + strings.Join(people, ", ")
			}
			out[name] = clean
		}
		return out, nil
	case []any:
		if at == "channel_folders" && !slices.ContainsFunc(value, moved) {
			for _, folder := range value {
				folder.(map[string]any)["order"] = "as they were made"
			}
		}
		out := []any{}
		for place, item := range value {
			// A new field gets its number as its order. Once someone orders them, each has its
			// place, from 0. That can be its number too, by chance. Then a newer one shows it,
			// because it has a place that isn't its number.
			if field, ok := item.(map[string]any); ok && field["field_data"] != nil && unordered(field) && fmt.Sprint(field["order"]) != fmt.Sprint(place) &&
				!slices.ContainsFunc(value, func(other any) bool {
					newer, ok := other.(map[string]any)
					return ok && number(newer["id"]) > number(field["id"]) && !unordered(newer)
				}) {
				field = maps.Clone(field)
				field["order"] = "as it was made"
				item = field
			}
			clean, err := c.value(at+"[]", item)
			if err != nil {
				return nil, err
			}
			out = append(out, clean)
		}
		for _, name := range sets {
			if at == name || strings.HasSuffix(at, "."+name) {
				slices.SortFunc(out, func(a, b any) int { return strings.Compare(text(a), text(b)) })
			}
		}
		return out, nil
	case json.Number:
		return c.number(at, value)
	case string:
		return c.text(at, value)
	}
	return value, nil
}

// moved says whether a folder has another place than its first, which is its own
// number. One that was sorted can have that place by chance, but not all of them.
func moved(folder any) bool {
	f, ok := folder.(map[string]any)
	return !ok || f["order"] != f["id"]
}

func text(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(data)
}

func (c cleaner) number(at string, value json.Number) (any, error) {
	kind, ok := rule(identifiers, at)
	if at == "id" {
		method, rest, _ := strings.Cut(c.request, " ")
		path, _, _ := strings.Cut(rest, " ")
		kind, ok = created[method+" "+path]
	}
	if at == "max_message_id" {
		// Someone's newest message. Cases about other things don't name it.
		if value.String() == "-1" {
			return "no message", nil
		}
		return "a message", nil
	}
	if at == "anchor" && (value == "0" || value == "10000000000000000") {
		return value, nil // before and after all messages
	}
	if value == "999999999" {
		return value, nil // belongs to nothing
	}
	if strings.HasPrefix(at, "custom_profile_field_types.") {
		return value, nil // a kind of field has the same number everywhere
	}
	if slices.Contains(counters, at) {
		return "a place", nil
	}
	last := strings.TrimSuffix(at[strings.LastIndex(at, ".")+1:], "[]")
	if !ok && (last == "id" || last == "ids" || strings.HasSuffix(last, "_id") || strings.HasSuffix(last, "_ids")) {
		return nil, fmt.Errorf("%s looks like an identifier. Add it to a table in clean.go", at)
	}
	if ok {
		name, ok := c.names.byID[kind+" "+value.String()]
		if !ok {
			return nil, fmt.Errorf("%s: %s %s has no name in this case", at, kind, value)
		}
		return kind + " " + name, nil
	}
	if when, ok := rule(times, at); ok {
		seconds, err := strconv.ParseFloat(value.String(), 64)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		if seconds < 1e6 && (strings.HasSuffix(at, "drafts[].timestamp") || strings.HasSuffix(at, "draft.timestamp")) {
			return value, nil // the case gave it
		}
		// The clocks of two containers are the same, but a time may be cut to
		// whole seconds.
		first, last := float64(c.began.Unix())-2, float64(c.ended.Unix())+2
		if when == later {
			if seconds < last {
				return nil, fmt.Errorf("%s: %s isn't after the case", at, value)
			}
			return "days after the start: " + strconv.Itoa(int((seconds-first+60)/(24*3600))), nil
		}
		if seconds > last || when == before && seconds > first+4 || when == during && seconds < first || seconds < first-366*24*3600 {
			return nil, fmt.Errorf("%s: %s isn't a time in seconds within its limits", at, value)
		}
		if strings.Contains(value.String(), ".") {
			return "time with a fraction", nil
		}
		return "time", nil
	}
	return value, nil
}

var (
	// People that someone names in their profile.
	listed      = regexp.MustCompile(`^\[\d+(,\d+)*\]$`)
	hiddenEmail = regexp.MustCompile(`user(\d+)@site-name`)
	// Links to a conversation and a message in it.
	linkPeople  = regexp.MustCompile(`#narrow/dm/([\d,]+)`)
	linkChannel = regexp.MustCompile(`#narrow/channel/(\d+)`)
	linkMessage = regexp.MustCompile(`/(near|with)/(\d+)`)
	// People and channels in a message's HTML.
	htmlPerson  = regexp.MustCompile(`data-user-id="\d+"`)
	htmlChannel = regexp.MustCompile(`data-stream-id="\d+"`)
	// People in the text of a message.
	mention = regexp.MustCompile(`\|\d+\*\*`)
	digits  = regexp.MustCompile(`\d+`)
	// Refusals name the person or group. The number that belongs to nobody stays.
	inRefusal = regexp.MustCompile(`(User group|user group ID:|channel ID|unknown channel) \d+|Channel with ID '\d+|(User|user ID:|member) '?\d+`)
	// Names of pictures come from the person or organization and a secret.
	picture = regexp.MustCompile(`(/user_avatars/)\d+/(?:[0-9a-f]{40,64}|user-\d+)(-medium)?(\.png)|(gravatar\.com/avatar/)[0-9a-f]{32,64}`)
	// A file's address. The realm is not always 1. The name after the last slash stays.
	uploadPath = regexp.MustCompile(`/user_uploads/(download/)?\d+/[0-9a-f]{1,2}/[A-Za-z0-9_-]{20,}/`)
	// Signed with a secret that each server makes for itself.
	previewKey = regexp.MustCompile(`/external_content/[0-9a-f]{40}/`)
	tempToken  = regexp.MustCompile(`/user_uploads/temporary/[A-Za-z0-9_-]+/`)
	pathID     = regexp.MustCompile(`\d+/[0-9a-f]{1,2}/[A-Za-z0-9_-]{20,}/`)
)

// hideFiles replaces a random file address with a fixed one. The address rewrite
// comes first, so the bare path doesn't rewrite it again.
func hideFiles(value string) string {
	value = previewKey.ReplaceAllString(value, "/external_content/(signature)/")
	value = uploadPath.ReplaceAllString(value, "/user_uploads/${1}(file)/")
	value = tempToken.ReplaceAllString(value, "/user_uploads/temporary/(secret)/")
	return pathID.ReplaceAllString(value, "(file)/")
}

func (c cleaner) text(at, value string) (any, error) {
	if form, ok := rule(secrets, at); ok && value != "" {
		if !form.MatchString(value) {
			return nil, fmt.Errorf("%s has the wrong form", at)
		}
		return "secret", nil
	}
	if at == "sender_realm_str" || strings.HasSuffix(at, ".sender_realm_str") {
		if value == "zulipinternal" {
			return value, nil // where Zulip keeps its own bots
		}
		if value != c.org.Realm {
			return nil, fmt.Errorf("%s: %q isn't this organization", at, value)
		}
		return "realm", nil
	}
	if last := at[strings.LastIndex(at, ".")+1:]; last == "date_joined" {
		// About people it's text, in whole minutes.
		joined, err := time.Parse("2006-01-02T15:04-07:00", value)
		if err != nil || joined.After(c.ended) || joined.Before(c.began.Add(-366*24*time.Hour)) {
			return nil, fmt.Errorf("%s: %q isn't a time in minutes within its limits", at, value)
		}
		return "time in minutes", nil
	}
	value = strings.ReplaceAll(value, c.org.URL, "site")
	_, host, _ := strings.Cut(c.org.URL, "://")
	value = strings.ReplaceAll(value, host, "site-name")
	name, _, _ := strings.Cut(host, ":")
	value = strings.ReplaceAll(value, "@"+name, "@site-name") // an address has no port
	value = picture.ReplaceAllString(value, "$1$4(secret)$2$3")
	value = hideFiles(value)
	var err error
	named := func(pattern *regexp.Regexp, kind string) {
		value = pattern.ReplaceAllStringFunc(value, func(found string) string {
			return digits.ReplaceAllStringFunc(found, func(id string) string {
				name, ok := c.names.byID[kind+" "+id]
				if !ok {
					err = fmt.Errorf("%s: %s %s has no name in this case", at, kind, id)
				}
				return "(" + name + ")"
			})
		})
	}
	if (at == "msg" || at == "desc") && !strings.Contains(value, "999999999") {
		for _, found := range inRefusal.FindAllString(value, -1) {
			kind := "person"
			if strings.Contains(strings.ToLower(found), "group") {
				kind = "group"
			} else if strings.Contains(strings.ToLower(found), "channel") {
				kind = "channel"
			}
			named(regexp.MustCompile(regexp.QuoteMeta(found)), kind)
		}
	}
	if strings.Contains(at, "profile_data.") || strings.HasSuffix(at, "custom_profile_field.value") {
		named(listed, "person")
	}
	named(hiddenEmail, "person")
	named(linkPeople, "person")
	named(linkChannel, "channel")
	named(linkMessage, "message")
	named(mention, "person")
	named(htmlPerson, "person")
	named(htmlChannel, "channel")
	return value, err
}
