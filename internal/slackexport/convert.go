package slackexport

import (
	"archive/zip"
	"cmp"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/occupysaas/whisperwell/internal/files"
	"github.com/occupysaas/whisperwell/internal/markup"
)

// usual is how a new server is set up, in the format of Zulip's export.
//
//go:embed usual.json
var usual []byte

type row = map[string]any

// Conversion is one of an export.
type Conversion struct {
	Archive string
	Folder  string // that is made
	NoFiles bool   // leaves files and pictures out
	Out     io.Writer
}

// someone is a person or bot.
type someone struct {
	id     int64
	name   string
	active bool
	row    row
}

// spot is a channel or conversation.
type spot struct {
	channel   bool
	id        int64
	recipient int64
	name      string
	inside    []int64
	topics    map[string]int // how many threads want this name
	threads   map[string]*thread
}

type thread struct {
	answers int
	topic   string
}

type converter struct {
	Conversion
	a        *archive
	root     *os.Root
	http     *http.Client
	people   map[string]*someone // by Slack's ID
	all      []*someone
	byID     map[string]*spot
	byFolder map[string]*spot
	spots    []*spot

	tables      map[string][]any // of realm.json
	attachments []any
	uploads     []any
	pictures    []any
	stats       map[string]map[string]int
	notes       int64
	left        map[string]int
}

const (
	mainTopic = "imported from Slack" // as Zulip calls it
	maxTopic  = 60
	noAddress = "@slack-import.invalid"
)

var colors = []string{"#76ce90", "#fae589", "#a6c7e5", "#e79ab5", "#bfd56f", "#f4ae55", "#b0a5fd", "#addfe5", "#f5ce6e", "#c2726a", "#94c849", "#bd86e5", "#ee7e4a", "#a6dcbf", "#95a5fd", "#53a063", "#9987e1", "#e4523d"}

// Run converts it.
func (v Conversion) Run(ctx context.Context) (err error) {
	z, err := zip.OpenReader(v.Archive)
	if err != nil {
		return fmt.Errorf("open the export: %w. It has to be the .zip file that Slack made", err)
	}
	defer func() { _ = z.Close() }()
	a, err := read(&z.Reader)
	if err != nil {
		return err
	}
	if err := os.Mkdir(v.Folder, 0o700); err != nil {
		return fmt.Errorf("make a new folder: %w", err)
	}
	root, err := os.OpenRoot(v.Folder)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	c := newConverter(v, a, root)
	return c.run(ctx)
}

func newConverter(v Conversion, a *archive, root *os.Root) *converter {
	return &converter{Conversion: v, a: a, root: root, http: client(), people: map[string]*someone{}, byID: map[string]*spot{}, byFolder: map[string]*spot{},
		tables: map[string][]any{}, stats: map[string]map[string]int{}, left: map[string]int{}}
}

func (c *converter) say(format string, values ...any) {
	_, _ = fmt.Fprintf(c.Out, format+"\n", values...)
}

func (c *converter) run(ctx context.Context) error {
	var set map[string]json.RawMessage
	if err := json.Unmarshal(usual, &set); err != nil {
		return err
	}
	for _, table := range []string{"zerver_realm", "zerver_realmuserdefault", "zerver_usergroup", "zerver_namedusergroup"} {
		var rows []any
		if err := json.Unmarshal(set[table], &rows); err != nil {
			return err
		}
		c.tables[table] = rows
	}
	var channelRow row
	if err := json.Unmarshal(set["channel"], &channelRow); err != nil {
		return err
	}
	for _, folder := range []string{"uploads", "avatars", "avatars/1", "emoji", "realm_icons"} {
		if err := c.root.Mkdir(folder, 0o700); err != nil {
			return err
		}
	}
	if err := c.savePeople(ctx); err != nil {
		return err
	}
	if err := c.places(channelRow); err != nil {
		return err
	}
	if err := c.look(); err != nil {
		return err
	}
	if err := c.messages(ctx); err != nil {
		return err
	}
	return c.finish()
}

// name makes one that a person can have here.
func name(list ...string) string {
	for _, s := range list {
		s = strings.Map(func(r rune) rune {
			if strings.ContainsRune("*`\\>\"@|", r) || unicode.IsControl(r) || r == unicode.ReplacementChar {
				return ' '
			}
			return r
		}, s)
		if s = markup.Cut(strings.Join(strings.Fields(s), " "), 100, ""); s != "" {
			return s
		}
	}
	return "Someone"
}

func (c *converter) add(ids []string, u user, active bool, known *someone) *someone {
	p := known
	if p == nil {
		p = &someone{id: int64(len(c.all) + 1), name: name(u.RealName, u.Profile.RealName, u.Profile.DisplayName, u.Name, u.Profile.Name), active: active}
		role := 400
		switch {
		case u.Guest || u.ChannelGuest:
			role = 600
		case u.Owner || u.FirstOwner:
			role = 100
		case u.Administers:
			role = 200
		}
		zone := u.Zone
		if _, err := time.LoadLocation(zone); err != nil || zone == "Local" {
			zone = ""
		}
		p.row = row{"id": p.id, "realm": 1, "delivery_email": u.Profile.Email, "full_name": p.name, "is_active": active, "role": role, "timezone": zone,
			"bot_type": nil, "bot_owner": nil, "default_all_public_streams": false, "default_sending_stream": nil, "default_events_register_stream": nil,
			"avatar_source": "G", "avatar_version": 1, "long_term_idle": false, "last_active_message_id": nil, "translate_emoticons": false, "default_language": "en",
			"date_joined": float64(time.Now().Unix())}
		if u.Bot {
			p.row["bot_type"], p.row["bot_owner"], p.row["role"] = 1, 1, 400
		}
		c.all = append(c.all, p)
		c.tables["zerver_userprofile"] = append(c.tables["zerver_userprofile"], p.row)
	}
	for _, id := range ids {
		c.people[id] = p
	}
	return p
}

// stranger is someone who wrote something and isn't in the list of people, such as an app or
// someone from another workspace. They can't sign in.
func (c *converter) stranger(id string, bot bool, about ...*profile) *someone {
	bot = bot || id == "USLACKBOT"
	u := user{ID: id, Bot: bot, Profile: profile{Email: "slack-" + strings.ToLower(safe(id)) + noAddress}}
	for _, p := range about {
		if p != nil {
			u.RealName = orElse(u.RealName, orElse(p.RealName, orElse(p.DisplayName, p.Name)))
		}
	}
	u.Name = "Slack " + safe(id)
	if bot {
		c.left["apps and bots that wrote something. They are turned off"]++
	} else {
		c.left["people from elsewhere, or whom Slack no longer lists. They are turned off"]++
	}
	return c.add([]string{id}, u, false, nil)
}

var unsafe = regexp.MustCompile(`[^\p{L}\p{N}._-]+`)

func safe(s string) string { return unsafe.ReplaceAllString(s, "-") }

func (c *converter) savePeople(ctx context.Context) error {
	var users []user
	if err := c.a.json("users.json", &users); err != nil {
		return err
	}
	// The first owner gets the first number. Where several have one address, whoever is active counts.
	rank := func(u user) int {
		switch {
		case u.Deleted || u.Bot:
			return 3
		case u.FirstOwner:
			return 0
		case u.Owner:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(users, func(x, y user) int { return cmp.Compare(rank(x), rank(y)) })
	if len(users) == 0 || rank(users[0]) > 1 || !strings.Contains(users[0].Profile.Email, "@") {
		return errors.New("no active owner in users.json has an email address, so nobody could sign in. Slack only adds addresses to exports that an owner or administrator makes")
	}
	byAddress := map[string]*someone{}
	type picture struct {
		p       *someone
		address string
	}
	var pictures []picture
	values := map[string][]row{}
	for _, u := range users {
		if u.ID == "" || c.people[u.ID] != nil {
			continue
		}
		active := !u.Deleted
		if u.ID == "USLACKBOT" {
			u.Bot = true
		}
		if u.Bot {
			if active {
				c.left["bots. They are turned off"]++
			}
			active, u.Profile.Email = false, ""
		}
		address := strings.ToLower(strings.TrimSpace(u.Profile.Email))
		if !strings.Contains(address, "@") {
			if active {
				c.left["people without an address in the export. They are turned off"]++
			}
			active, address = false, "slack-"+strings.ToLower(safe(u.ID))+noAddress
		}
		u.Profile.Email = address
		if first := byAddress[address]; first != nil {
			c.add([]string{u.ID}, u, active, first)
			c.left["accounts with the same address as another one. They are one now"]++
			continue
		}
		p := c.add([]string{u.ID}, u, active, nil)
		byAddress[address] = p
		for field, value := range map[string]string{"Job title": u.Profile.Title, "Phone": u.Profile.Phone} {
			if value = markup.Cut(strings.TrimSpace(value), 50, "…"); value != "" && !u.Bot {
				values[field] = append(values[field], row{"user_profile": p.id, "value": value})
			}
		}
		if at := orElse(u.Profile.Original, orElse(u.Profile.Large, u.Profile.Small)); u.Profile.Hash != "" && atSlack(at) {
			pictures = append(pictures, picture{p, at})
		}
	}
	for n, field := range slices.Sorted(maps.Keys(values)) {
		c.tables["zerver_customprofilefield"] = append(c.tables["zerver_customprofilefield"], row{"id": n + 1, "realm": 1, "name": field, "field_type": 1, "hint": "", "field_data": "",
			"order": n + 1, "display_in_profile_summary": false, "required": false, "editable_by_user": true, "use_for_user_matching": false})
		for _, v := range values[field] {
			v["id"], v["field"] = len(c.tables["zerver_customprofilefieldvalue"])+1, n+1
			c.tables["zerver_customprofilefieldvalue"] = append(c.tables["zerver_customprofilefieldvalue"], v)
		}
	}
	if c.NoFiles {
		c.leave("pictures of people", len(pictures))
		return nil
	}
	c.say("Fetching %d pictures of people", len(pictures))
	return atOnce(ctx, pictures, func(one picture) error {
		name := fmt.Sprintf("1/%d", one.p.id)
		return c.fetch(ctx, one.address, "avatars/"+name+".original", false)
	}, func(one picture, err error) {
		if err != nil {
			c.left["pictures of people that Slack no longer has"]++
			return
		}
		one.p.row["avatar_source"] = "U"
		c.pictures = append(c.pictures, row{"realm_id": 1, "user_profile_id": one.p.id, "path": fmt.Sprintf("1/%d.original", one.p.id)})
	})
}

func (c *converter) leave(what string, n int) {
	if n > 0 {
		c.left[what] += n
	}
}

// atOnce does something for several things at the same time, and says how each went, one
// after the other. It stops only if the whole is cancelled or this computer has a problem.
func atOnce[T any](ctx context.Context, all []T, do func(T) error, done func(T, error)) error {
	var mu sync.Mutex
	var broken error
	places := make(chan struct{}, 6)
	var work sync.WaitGroup
	for _, one := range all {
		places <- struct{}{}
		mu.Lock()
		stop := broken != nil || ctx.Err() != nil
		mu.Unlock()
		if stop {
			<-places
			break
		}
		work.Go(func() {
			defer func() { <-places }()
			err := do(one)
			mu.Lock()
			defer mu.Unlock()
			if err != nil && !errors.Is(err, errGone) {
				broken = err
				return
			}
			done(one, err)
		})
	}
	work.Wait()
	return cmp.Or(broken, ctx.Err())
}

func (c *converter) members(ids []string) []int64 {
	var all []int64
	for _, id := range ids {
		if id == "" {
			continue
		}
		p := c.people[id]
		if p == nil {
			p = c.stranger(id, false)
		}
		all = append(all, p.id)
	}
	slices.Sort(all)
	return slices.Compact(all)
}

func (c *converter) places(like row) error {
	taken := map[string]bool{}
	number, talks := int64(0), int64(0)
	for _, kind := range []struct {
		file    string
		private bool
		what    string
	}{{"channels.json", false, "public channels"}, {"groups.json", true, "private channels"}} {
		var list []channel
		if err := c.a.json(kind.file, &list); err != nil {
			return err
		}
		c.say("%6d %s", len(list), kind.what)
		for _, one := range list {
			number++
			s := &spot{channel: true, id: number, recipient: number * 2, name: markup.Cut(name(one.Name), 55, ""), inside: c.members(one.Members), topics: map[string]int{}, threads: map[string]*thread{}}
			for n := 2; taken[strings.ToLower(s.name)]; n++ {
				s.name = fmt.Sprintf("%s (%d)", markup.Cut(name(one.Name), 50, ""), n)
			}
			taken[strings.ToLower(s.name)] = true
			about, _, _ := c.text(orElse(one.Purpose.Value, one.Topic.Value))
			r := maps.Clone(like)
			maps.Copy(r, row{"id": s.id, "recipient": s.recipient, "name": s.name, "description": strings.Join(strings.Fields(about), " "), "creator": nil,
				"date_created": one.Created, "deactivated": one.Archived, "invite_only": kind.private, "history_public_to_subscribers": true})
			if p := c.people[one.Creator]; p != nil {
				r["creator"] = p.id
			}
			c.tables["zerver_stream"] = append(c.tables["zerver_stream"], r)
			if !kind.private && !one.Archived && (one.General || one.Name == "general") {
				c.tables["zerver_defaultstream"] = append(c.tables["zerver_defaultstream"], row{"id": s.id, "realm": 1, "stream": s.id})
			}
			c.place(s, 2, one.ID, one.Name)
		}
	}
	same := map[string]*spot{}
	for _, kind := range []struct{ file, what string }{{"mpims.json", "group conversations"}, {"dms.json", "direct conversations"}} {
		var list []channel
		if err := c.a.json(kind.file, &list); err != nil {
			return err
		}
		c.say("%6d %s", len(list), kind.what)
		for _, one := range list {
			inside := c.members(one.Members)
			if len(inside) == 0 {
				c.left["conversations without people"]++
				continue
			}
			s := same[fmt.Sprint(inside)]
			if s == nil {
				talks++
				s = &spot{id: talks, recipient: talks*2 + 1, inside: inside, threads: map[string]*thread{}}
				same[fmt.Sprint(inside)] = s
				c.tables["zerver_huddle"] = append(c.tables["zerver_huddle"], row{"id": s.id, "recipient": s.recipient, "group_size": len(inside)})
				c.place(s, 3, one.ID, one.Name)
			}
			c.byID[one.ID], c.byFolder[one.ID] = s, s
			if one.Name != "" {
				c.byFolder[one.Name] = s
			}
		}
	}
	return nil
}

func (c *converter) place(s *spot, kind int, folders ...string) {
	c.spots = append(c.spots, s)
	c.byID[folders[0]] = s
	for _, f := range folders {
		if f != "" && c.byFolder[f] == nil {
			c.byFolder[f] = s
		}
	}
	c.tables["zerver_recipient"] = append(c.tables["zerver_recipient"], row{"id": s.recipient, "type": kind, "type_id": s.id})
	color := colors[int(s.id)%len(colors)]
	for _, p := range s.inside {
		c.tables["zerver_subscription"] = append(c.tables["zerver_subscription"], row{"id": len(c.tables["zerver_subscription"]) + 1, "recipient": s.recipient, "user_profile": p, "active": true,
			"color": color, "is_muted": false, "pin_to_top": false, "desktop_notifications": nil, "audible_notifications": nil, "push_notifications": nil,
			"email_notifications": nil, "wildcard_mentions_notify": nil})
	}
}

// skipped are messages that say little, as in Zulip, and those with a kind that isn't built.
var skipped = []string{"pinned_item", "unpinned_item", "channel_join", "channel_leave", "channel_name", "group_join", "group_leave", "group_name"}

var moment = regexp.MustCompile(`^\d{1,11}(\.\d{1,6})?$`)

// day reads the messages of one file that come along.
func (c *converter) day(file string) (all []*message, err error) {
	s := c.byFolder[path.Dir(file)]
	if s == nil {
		return nil, nil
	}
	if err := c.a.json(file, &all); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(m *message) bool {
		if m == nil || m.User == "U00" || slices.Contains(skipped, m.Subtype) || !moment.MatchString(m.Time) || m.sender() == "" {
			return true
		}
		m.in = s
		return false
	}), nil
}

func (m *message) sender() string {
	if m.Subtype == "file_comment" && m.Comment != nil && m.Comment.User != "" {
		return m.Comment.User
	}
	if m.User == "" && m.File != nil && m.File.User != "" {
		return m.File.User
	}
	return orElse(m.User, m.BotID)
}

func (m *message) answers() bool { return m.Thread != "" && m.Thread != m.Time }

// look goes through all messages once, for who isn't in the list and how long threads are.
func (c *converter) look() error {
	n, first, last, elsewhere := 0, "", "", map[string]bool{}
	for _, file := range c.a.days {
		if c.byFolder[path.Dir(file)] == nil {
			elsewhere[path.Dir(file)] = true
		}
		all, err := c.day(file)
		if err != nil {
			return err
		}
		for _, m := range all {
			n++
			if c.people[m.sender()] == nil {
				c.stranger(m.sender(), m.User == "", m.UserProfile, &profile{RealName: m.Username}, m.BotProfile)
			}
			if m.answers() {
				t := m.in.threads[m.Thread]
				if t == nil {
					t = &thread{}
					m.in.threads[m.Thread] = t
				}
				t.answers++
			}
		}
		if len(all) > 0 {
			last = strings.TrimSuffix(path.Base(file), ".json")
			first = orElse(first, last)
		}
	}
	c.leave("folders with messages of a channel that the export doesn't list", len(elsewhere))
	c.say("%6d messages", n)
	if n > 0 {
		c.say("\nThe messages are from %s to %s. If older ones are missing, Slack left them out: exports of free", first, last)
		c.say("plans have only the last months. Most plans also leave out private channels and conversations.\n")
	}
	return nil
}

func (c *converter) messages(ctx context.Context) error {
	id, file := int64(0), 0
	var saved, notes []any
	flush := func() error {
		if len(saved) == 0 {
			return nil
		}
		file++
		name := fmt.Sprintf("messages-%06d", file)
		c.stats[name] = map[string]int{"zerver_message": len(saved), "zerver_usermessage": len(notes)}
		err := c.write(name+".json", row{"zerver_message": saved, "zerver_usermessage": list(notes)})
		saved, notes = nil, nil
		return err
	}
	for at := 0; at < len(c.a.days); {
		// All channels of one day, in the order of the messages.
		date := path.Base(c.a.days[at])
		var all []*message
		for ; at < len(c.a.days) && path.Base(c.a.days[at]) == date; at++ {
			more, err := c.day(c.a.days[at])
			if err != nil {
				return err
			}
			all = append(all, more...)
		}
		slices.SortStableFunc(all, func(x, y *message) int {
			a, _ := strconv.ParseFloat(x.Time, 64)
			b, _ := strconv.ParseFloat(y.Time, 64)
			return cmp.Compare(a, b)
		})
		links, err := c.files(ctx, all, id)
		if err != nil {
			return err
		}
		for n, m := range all {
			id++
			from := c.people[m.sender()]
			text, mentioned, everyone := c.text(strings.Join(slices.DeleteFunc([]string{m.Text, c.more(m)}, func(s string) bool { return s == "" }), "\n\n"))
			if slices.Contains([]string{"me_message", "bot_add", "sh_room_created"}, m.Subtype) && text != "" {
				text = "/me " + text
			}
			topic := ""
			whole := strings.Join(slices.DeleteFunc([]string{text, links[n]}, func(s string) bool { return s == "" }), "\n")
			if m.in.channel {
				var end string
				topic, end = c.topic(m, text)
				whole += end
			}
			saved = append(saved, row{"id": id, "realm": 1, "sender": from.id, "recipient": m.in.recipient, "type": 1, "sending_client": 1, "subject": topic, "content": whole,
				"rendered_content": nil, "date_sent": json.Number(m.Time), "last_edit_time": nil, "edit_history": nil, "is_channel_message": m.in.channel})
			for _, p := range m.in.inside {
				c.notes++
				flags := 1 // all is read
				if slices.Contains(mentioned, p) {
					flags |= 1 << 3
				}
				if everyone {
					flags |= 1 << 4
				}
				notes = append(notes, row{"id": c.notes, "message": id, "user_profile": p, "flags_mask": flags})
			}
			c.react(id, m)
			if len(saved) >= 5000 || len(notes) >= 200000 {
				if err := flush(); err != nil {
					return err
				}
			}
		}
	}
	return flush()
}

// topic is where a message goes, and what the first of a thread says at its end.
func (c *converter) topic(m *message, text string) (topic, end string) {
	t := m.in.threads[m.Thread]
	if m.Thread == "" || t == nil {
		return mainTopic, ""
	}
	if t.topic == "" {
		seconds, _ := strconv.ParseFloat(m.Thread, 64)
		date := time.Unix(int64(seconds), 0).UTC().Format(time.DateOnly)
		if m.answers() {
			text = "(the first message is missing)"
		}
		clean := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || r == unicode.ReplacementChar || r >= 0xfdd0 && r < 0xfdf0 || r&0xfffe == 0xfffe {
				return ' '
			}
			return r
		}, withoutMarks(text))
		base := strings.TrimSpace(date + " " + strings.Join(strings.Fields(clean), " "))
		t.topic = markup.Cut(base, maxTopic, "…")
		for n := 2; m.in.topics[strings.ToLower(t.topic)] > 0; n++ {
			count := fmt.Sprintf(" (%d)", n)
			t.topic = markup.Cut(base, maxTopic-len(count), "…") + count
		}
		m.in.topics[strings.ToLower(t.topic)]++
	}
	if m.answers() {
		return t.topic, ""
	}
	many := "replies"
	if t.answers == 1 {
		many = "reply"
	}
	return mainTopic, fmt.Sprintf("\n\n*%d %s in* [%s](#narrow/channel/%s/topic/%s)", t.answers, many, markup.Label(t.topic), markup.ChannelInHash(m.in.id, m.in.name), markup.InHash(t.topic))
}

var (
	aMention = regexp.MustCompile(`([@#])\*\*([^*|]+)(\|\d+)?\*\*`)
	aLink    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
)

// withoutMarks is a text for the name of a topic, which has no formatting.
func withoutMarks(text string) string {
	text = aLink.ReplaceAllString(aMention.ReplaceAllString(text, "$1$2"), "$1")
	return strings.NewReplacer("**", "", "~~", "", "`", "").Replace(text)
}

func (c *converter) react(id int64, m *message) {
	seen := map[string]bool{}
	for _, r := range m.Reactions {
		ours, code, ok := emoji(r.Name)
		if !ok {
			c.leave("reactions with an emoji that only Slack or that workspace has", len(r.Users))
			continue
		}
		for _, who := range r.Users {
			p := c.people[who]
			if p == nil {
				c.left["reactions of people who aren't in the export"]++
				continue
			}
			key := fmt.Sprint(p.id, " ", code)
			if seen[key] {
				continue // in another color, or from the other of two accounts
			}
			seen[key] = true
			c.tables["zerver_reaction"] = append(c.tables["zerver_reaction"], row{"id": len(c.tables["zerver_reaction"]) + 1, "message": id, "user_profile": p.id,
				"emoji_name": ours, "emoji_code": code, "reaction_type": "unicode_emoji"})
		}
	}
}

// files fetches what was uploaded with these messages. It returns the links for each.
func (c *converter) files(ctx context.Context, all []*message, before int64) ([]string, error) {
	type upload struct {
		message, place int
		file           file
		path           string
	}
	var wanted []upload
	links := make([][]string, len(all))
	for n, m := range all {
		list := m.Files
		if len(list) == 0 && m.File != nil && m.Subtype == "file_share" {
			list = []file{*m.File}
		}
		for _, f := range list {
			if f.Mode == "tombstone" || f.Mode == "hidden_by_limit" || f.Access == "access_denied" || f.Access == "file_not_found" {
				c.left["files that were deleted, or that Slack doesn't give out"]++
				continue
			}
			title := label(orElse(f.Title, orElse(f.Name, "file")))
			if u, err := url.Parse(f.Address); err != nil || u.Hostname() != "files.slack.com" {
				// One that is elsewhere, such as at Google.
				if err == nil && (u.Scheme == "https" || u.Scheme == "http") {
					links[n] = append(links[n], "["+title+"]("+strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29").Replace(f.Address)+")")
				}
				continue
			}
			links[n] = append(links[n], "*("+title+": this file didn't come along)*")
			if c.NoFiles {
				c.left["files"]++
				continue
			}
			short := strings.Trim(safe(orElse(f.Name, "file")), ".-")
			if len(short) > 100 {
				end := path.Ext(short)
				if len(end) > 10 {
					end = ""
				}
				short = markup.Cut(short, 30, "") + end
			}
			one := upload{n, len(links[n]) - 1, f, fmt.Sprintf("1/%x/%s/", n%256, rand.Text()[:24]) + orElse(short, "file")}
			if !files.ValidPath(one.path) {
				one.path = path.Dir(one.path) + "/file"
			}
			if err := c.root.MkdirAll("uploads/"+path.Dir(one.path), 0o700); err != nil {
				return nil, err
			}
			wanted = append(wanted, one)
		}
	}
	err := atOnce(ctx, wanted, func(one upload) error {
		return c.fetch(ctx, one.file.Address, "uploads/"+one.path, strings.HasPrefix(one.file.Kind, "text/html"))
	}, func(one upload, err error) {
		if err != nil {
			c.left["files that Slack no longer has, or whose address in the export has expired"]++
			return
		}
		links[one.message][one.place] = "[" + label(orElse(one.file.Title, orElse(one.file.Name, "file"))) + "](/user_uploads/" + one.path + ")"
		owner := c.people[all[one.message].sender()].id
		c.attachments = append(c.attachments, row{"id": len(c.attachments) + 1, "realm": 1, "owner": owner, "file_name": orElse(one.file.Name, "file"), "path_id": one.path, "content_type": one.file.Kind,
			"create_time": one.file.Created, "size": one.file.Size, "messages": []int64{before + int64(one.message) + 1}})
		c.uploads = append(c.uploads, row{"realm_id": 1, "user_profile_id": owner, "path": one.path, "s3_path": one.path, "size": one.file.Size})
		if n := len(c.attachments); n%500 == 0 {
			c.say("%6d files so far", n)
		}
	})
	out := make([]string, len(all))
	for n, l := range links {
		out[n] = strings.Join(l, "\n")
	}
	return out, err
}

func label(s string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("[", "(", "]", ")", "*", "", "`", "'").Replace(s)), " ")
}

func list(rows []any) []any {
	if rows == nil {
		return []any{}
	}
	return rows
}

// empty are tables that the import looks for and Slack has nothing for.
var empty = []string{"zerver_userprofile", "zerver_userprofile_mirrordummy", "zerver_userprofile_crossrealm", "zerver_service", "zerver_usergroupmembership", "zerver_groupgroupmembership", "zerver_channelfolder",
	"zerver_stream", "zerver_defaultstream", "zerver_recipient", "zerver_huddle", "zerver_subscription", "zerver_realmfilter", "zerver_customprofilefield", "zerver_customprofilefieldvalue",
	"zerver_realmemoji", "zerver_muteduser", "zerver_alertword", "zerver_usertopic", "zerver_userstatus", "zerver_realmauditlog", "zerver_reaction", "zerver_submessage"}

func (c *converter) finish() error {
	c.tables["zerver_client"] = []any{row{"id": 1, "name": "Slack"}}
	realm := row{}
	for _, table := range empty {
		realm[table] = []any{}
	}
	counts := map[string]int{}
	for table, rows := range c.tables {
		realm[table] = rows
	}
	for table, rows := range realm {
		counts[table] = len(rows.([]any))
	}
	c.stats["realm"], c.stats["attachment"] = counts, map[string]int{"zerver_attachment": len(c.attachments)}
	for name, value := range map[string]any{
		"realm.json": realm, "attachment.json": row{"zerver_attachment": list(c.attachments)}, "stats.json": c.stats, "uploads/records.json": list(c.uploads),
		"avatars/records.json": list(c.pictures), "emoji/records.json": []any{}, "realm_icons/records.json": []any{},
		// People chose nothing here yet, so that an administrator's choice counts.
		"whisperwell.json": row{"edited_settings": row{}},
	} {
		if err := c.write(name, value); err != nil {
			return err
		}
	}
	if len(c.left) > 0 {
		c.say("This doesn't come along, or not as it was:")
		for _, what := range slices.Sorted(maps.Keys(c.left)) {
			c.say("%10d  %s", c.left[what], what)
		}
	}
	// Last, as the import looks for it first.
	return c.write("migration_status.json", row{"zulip_version": "13.5"})
}

func (c *converter) write(name string, value any) error {
	f, err := c.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(value)
	return errors.Join(err, f.Close())
}
