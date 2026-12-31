package imports

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/access"
	"github.com/occupysaas/whisperwell/internal/markup"
	"github.com/occupysaas/whisperwell/internal/messages"
	xhtml "golang.org/x/net/html"
)

// Zulip's flags have places in one number.
const (
	seen        = 1 << 0
	historical  = 1 << 10
	resolvedMsg = 2 // the type of a message that says that a topic was resolved
)

var flagNames = map[int64]string{1 << 1: "starred", 1 << 2: "collapsed", 1 << 3: "mentioned", 1 << 4: "stream_wildcard_mentioned",
	1 << 5: "topic_wildcard_mentioned", 1 << 6: "group_mentioned", 1 << 9: "has_alert_word"}

type note struct{ message, person, flags int64 }

func readNote(r row) note { return note{r.id("message"), r.id("user_profile"), r.id("flags_mask")} }

// text is one to format, with what Zulip made of it.
type text struct {
	content, theirs string
	emoticons       bool
	html            *string
}

type edit struct {
	User      *int64  `json:"user_id"`
	Time      float64 `json:"timestamp"`
	Content   *string `json:"prev_content"`
	HTML      *string `json:"prev_rendered_content"`
	Topic     *string `json:"prev_topic"`
	NewTopic  *string `json:"topic"`
	Channel   *int64  `json:"prev_stream"`
	NewStream *int64  `json:"stream"`
}

// messages saves one file of them, with their earlier versions, and what people noted.
func (i *Import) messages(ctx context.Context, tx pgx.Tx, file string) error {
	look, err := i.look(ctx, tx)
	if err != nil {
		return err
	}
	type message struct {
		id, sender    int64
		channel, talk any
		topic         *string
		sent          time.Time
		program       string
		last          *int64
		resolved      bool
		text          *text
	}
	type version struct {
		message, editor, edited int64
		channel                 any
		topic                   *string
		text                    *text
		newChannel              *int64
		newTopic                *string
		content                 bool
	}
	var all []message
	var versions []version
	var texts []*text
	cut := 0
	format := func(content, theirs string, sender int64) *text {
		t := &text{content: content, theirs: theirs}
		if p := i.people[sender]; p != nil {
			t.emoticons = p.emoticons
		}
		texts = append(texts, t)
		return t
	}
	clean := func(content string) string {
		content = strings.ReplaceAll(content, "\x00", "")
		if strings.TrimSpace(content) == "" {
			return "(deleted)" // what Zulip writes too
		}
		short := markup.Content(content)
		if short != content {
			cut++
		}
		return short
	}
	flags := into("message_flags", "user_id message_id flags")
	starred := int64(0)
	err = i.x.each(file, map[string]func(row) error{
		"zerver_message": func(r row) error {
			m := message{id: r.id("id"), sender: r.id("sender"), sent: r.time("date_sent"), resolved: r.id("type") == resolvedMsg}
			at, ok := i.places[r.id("recipient")]
			if !ok {
				r.fail("recipient", "isn't in the export")
			}
			program, ok := i.programs[r.id("sending_client")]
			if !ok {
				r.fail("sending_client", "isn't in the export")
			}
			m.program = program
			if i.people[m.sender] == nil {
				if err := i.otherBot(ctx, tx, m.sender); err != nil {
					return fmt.Errorf("%s: number %d: %w", r.table, m.id, err)
				}
			}
			content := clean(r.text("content"))
			theirs := ""
			if !r.null("rendered_content") {
				theirs = r.text("rendered_content")
			}
			m.text = format(content, theirs, m.sender)
			if at.channel {
				topic := r.text("subject")
				m.channel, m.topic = at.id, &topic
			} else {
				m.talk = at.id
			}
			if t := maybe[float64](r, "last_edit_time"); t != nil {
				seconds := int64(*t)
				m.last = &seconds
			}
			var edits []edit
			if h := maybe[string](r, "edit_history"); h != nil && *h != "" {
				if json.Unmarshal([]byte(*h), &edits) != nil {
					r.fail("edit_history", "can't be read")
				}
			}
			if *r.problem != nil {
				return nil
			}
			// They begin with the newest. So each says what was there before it, going back.
			channel, topic, now := m.channel, m.topic, m.text
			before := make([]version, 0, len(edits))
			for _, e := range edits {
				v := version{message: m.id, edited: int64(e.Time), content: e.Content != nil}
				v.editor = i.noticesBot()
				if e.User != nil {
					v.editor = *e.User
				} else if e.Content != nil {
					v.editor = m.sender // nobody else could change a text
				}
				if e.Content != nil {
					page := ""
					if e.HTML != nil {
						page = *e.HTML
					}
					now = format(clean(*e.Content), page, m.sender)
				}
				if e.Topic != nil {
					v.newTopic = topic
					topic = e.Topic
				}
				if e.Channel != nil && m.channel != nil {
					if old, ok := channel.(int64); ok {
						v.newChannel = &old
					}
					channel = *e.Channel
				}
				if m.last == nil || *m.last < v.edited {
					stamp := v.edited
					m.last = &stamp
				}
				v.channel, v.topic, v.text = channel, topic, now
				before = append(before, v)
			}
			slices.Reverse(before)
			versions = append(versions, before...)
			all = append(all, m)
			return nil
		},
		"zerver_usermessage": func(r row) error {
			n := readNote(r)
			names := []string{}
			for bit, name := range flagNames {
				if n.flags&bit != 0 {
					names = append(names, name)
				}
			}
			if len(names) > 0 {
				slices.Sort(names)
				flags.add(n.person, n.message, names)
				if n.flags&(1<<1) != 0 {
					starred++
				}
			}
			return nil
		},
	})
	if err != nil {
		return err
	}
	if err := look.formatAll(ctx, texts); err != nil {
		return err
	}
	saved := into("messages", `message_id channel_id conversation_id arrival sender_id sent_at topic content client rendered_content
		rendered_content_version last_edit_timestamp resolution_notice`)
	history := into("message_history", `message_id editor edited channel_id topic content rendered_content rendered_content_version
		new_channel new_topic changed_content`)
	for _, m := range all {
		var version any
		if m.text.html != nil {
			version = markup.Version
		}
		saved.add(m.id, m.channel, m.talk, m.id, m.sender, m.sent, m.topic, m.text.content, m.program, m.text.html, version, m.last, m.resolved)
	}
	failed := 0
	for _, t := range texts {
		if t.html == nil {
			failed++
		}
	}
	for _, v := range versions {
		if i.people[v.editor] == nil {
			if err := i.otherBot(ctx, tx, v.editor); err != nil {
				return fmt.Errorf("an edit of message %d: %w", v.message, err)
			}
		}
		page, version := "", 0
		if v.text.html != nil {
			page, version = *v.text.html, markup.Version
		}
		history.add(v.message, v.editor, v.edited, v.channel, v.topic, v.text.content, page, version, v.newChannel, v.newTopic, v.content)
	}
	i.state.leave("texts that were too long. They are shorter now", cut)
	i.state.leave("texts that are too nested to format. They are shown as they were written", failed)
	i.state.Saved["messages"] += int64(len(all))
	i.state.Saved["changes to messages"] += int64(len(versions))
	i.state.Saved["starred messages"] += starred
	return quietly(ctx, tx, []string{"messages", "users"}, func() error { return saveAll(ctx, tx, saved, history, flags) })
}

func (i *Import) noticesBot() int64 {
	for id, name := range i.bots {
		if name == noticesBot {
			return id
		}
	}
	return i.owner.id
}

// look has what all texts can refer to.
type look struct {
	emoji      map[string]string
	pictures   map[string]markup.Picture
	linkifiers []markup.Linkifier
	groups     map[int64]int64
}

func (i *Import) look(ctx context.Context, tx pgx.Tx) (*look, error) {
	l := &look{emoji: map[string]string{}, pictures: map[string]markup.Picture{}, groups: i.state.Groups}
	rows, err := tx.Query(ctx, "SELECT name, path FROM realm_emoji WHERE NOT deactivated")
	if err != nil {
		return nil, err
	}
	var name, path string
	if _, err = pgx.ForEachRow(rows, []any{&name, &path}, func() error { l.emoji[name] = markup.EmojiPrefix + path; return nil }); err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, "SELECT f.path, p.width, p.height, f.mime_type FROM files f JOIN file_previews p ON p.file_id = f.id WHERE f.path IS NOT NULL")
	if err != nil {
		return nil, err
	}
	var p markup.Picture
	if _, err = pgx.ForEachRow(rows, []any{&path, &p.Width, &p.Height, &p.Type}, func() error { l.pictures[path] = p; return nil }); err != nil {
		return nil, err
	}
	l.linkifiers, err = access.Linkifiers(ctx, tx)
	return l, err
}

// formatAll formats on all processors. A text that can't be formatted has no HTML then.
func (l *look) formatAll(ctx context.Context, texts []*text) error {
	next := make(chan *text)
	errs := make(chan error, runtime.GOMAXPROCS(0))
	var work sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		work.Go(func() {
			for t := range next {
				if err := l.format(ctx, t); err != nil {
					select {
					case errs <- err:
					default:
					}
				}
			}
		})
	}
	for _, t := range texts {
		next <- t
	}
	close(next)
	work.Wait()
	select {
	case err := <-errs:
		return err
	default:
		return ctx.Err()
	}
}

func (l *look) format(ctx context.Context, t *text) error {
	q, err := markup.RequestsFor(ctx, t.content)
	if errors.Is(err, markup.ErrLimit) {
		return nil
	}
	if err != nil {
		return err
	}
	o := l.meant(t.theirs, q)
	o.Emoticons, o.Linkifiers, o.Emoji = t.emoticons, l.linkifiers, l.emoji
	o.Pictures = map[string]markup.Picture{}
	for _, f := range q.Files {
		path, err := url.PathUnescape(f)
		if p, ok := l.pictures[path]; ok && err == nil {
			o.Pictures[f] = p
		}
	}
	r, err := markup.Render(ctx, t.content, o)
	if errors.Is(err, markup.ErrLimit) {
		return nil
	}
	if err == nil {
		t.html = &r.HTML
	}
	return err
}

// meant finds out whom and what a text meant when it was written, from what Zulip made of
// it. A name can belong to someone else since, and what Zulip didn't link, the writer
// could be wrong about or not allowed to know. Nothing else is taken from that HTML.
func (l *look) meant(theirs string, q markup.Requests) markup.Options {
	o := markup.Options{ByName: map[string]markup.User{}, ByID: map[int]markup.User{}, Groups: map[string]int{}, Channels: map[string]markup.ChannelInfo{}}
	people, groups := map[string]markup.User{}, map[string]int{}
	type link struct {
		id, with int // with is a message that finds the topic after it moved
		text     string
	}
	var links []link
	d := xhtml.NewTokenizer(strings.NewReader(theirs))
	for {
		kind := d.Next()
		if kind == xhtml.ErrorToken {
			break
		}
		if kind != xhtml.StartTagToken {
			continue
		}
		t := d.Token()
		have := map[string]string{}
		for _, a := range t.Attr {
			have[a.Key] = a.Val
		}
		person, group, channel := have["data-user-id"], have["data-user-group-id"], have["data-stream-id"]
		if person == "" && group == "" && channel == "" || d.Next() != xhtml.TextToken {
			continue
		}
		says := html.UnescapeString(string(d.Raw()))
		classes := strings.Fields(have["class"])
		switch number, err := strconv.Atoi(cmp.Or(person, group, channel)); {
		case err != nil: // such as * for everyone
		case person != "":
			name := strings.TrimPrefix(says, "@")
			quiet := slices.Contains(classes, "silent")
			if old, ok := o.ByID[number]; ok {
				quiet = quiet && old.Inactive
			}
			u := markup.User{ID: number, Name: name, Inactive: quiet}
			o.ByID[number], people[strings.ToLower(name)] = u, u
		case group != "":
			groups[strings.ToLower(strings.TrimPrefix(says, "@"))] = int(l.groups[int64(number)])
		default:
			_, with, _ := strings.Cut(have["href"], "/with/")
			message, _ := strconv.Atoi(with)
			links = append(links, link{number, message, strings.ToLower(says)})
		}
	}
	for _, n := range q.People {
		if u, ok := people[strings.ToLower(n)]; ok {
			o.ByName[n] = u
		}
	}
	for _, n := range q.Groups {
		if id := groups[strings.ToLower(n)]; id != 0 {
			o.Groups[n] = id
		}
	}
	for _, c := range q.Channels {
		wanted := "#" + strings.ToLower(c.Name)
		for _, link := range links {
			if link.text != wanted && !strings.HasPrefix(link.text, wanted+" > ") {
				continue
			}
			info, ok := o.Channels[c.Name]
			if !ok {
				info = markup.ChannelInfo{ID: link.id, With: map[string]int{}}
			}
			if link.with > 0 && link.text == wanted+" > "+strings.ToLower(c.Topic) {
				info.With[c.Topic] = link.with
			}
			o.Channels[c.Name] = info
		}
	}
	return o
}

// details are what other tables say about messages.
func (i *Import) details(ctx context.Context, tx pgx.Tx) error {
	custom := map[string]bool{}
	rows, err := tx.Query(ctx, "SELECT emoji_id::text FROM realm_emoji")
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		custom[id] = true
	}
	const many = 10000
	reactions := into("reactions", "message_id user_id emoji_name emoji_code reaction_type")
	lost, others, votes := 0, 0, 0
	polls := map[int64]bool{}
	err = i.x.each("realm", map[string]func(row) error{
		"zerver_reaction": func(r row) error {
			if !knownEmoji(custom, r.text("reaction_type"), r.text("emoji_code")) {
				lost++
				return nil
			}
			reactions.add(r.id("message"), r.id("user_profile"), r.text("emoji_name"), r.text("emoji_code"), r.text("reaction_type"))
			i.state.Saved["reactions"]++
			if len(reactions.rows) == many && *r.problem == nil {
				return reactions.save(ctx, tx)
			}
			return nil
		},
		"zerver_submessage": func(r row) error {
			message, sender := r.id("message"), r.id("sender")
			poll, begun := polls[message]
			if begun && !poll {
				return nil
			}
			kind, key, text, err := messages.ImportedPoll(sender, r.text("content"), !begun)
			if !begun {
				polls[message] = err == nil
			}
			if err != nil {
				if begun {
					votes++
				} else {
					others++
				}
				return nil
			}
			if _, err = tx.Exec(ctx, "DELETE FROM submessages WHERE message_id = $1 AND kind = $2 AND key = $3 AND sender_id = $4", message, kind, key, sender); err != nil {
				return private(err)
			}
			_, err = tx.Exec(ctx, "INSERT INTO submessages (message_id, sender_id, kind, key, content) VALUES ($1, $2, $3, $4, $5)", message, sender, kind, key, text)
			return private(err)
		},
	})
	if err != nil {
		return err
	}
	for _, isPoll := range polls {
		if isPoll {
			i.state.Saved["polls"]++
		}
	}
	i.state.leave("reactions with an emoji that doesn't exist here", lost)
	i.state.leave("to-do lists. They aren't built yet, so they are shown as text", others)
	i.state.leave("changes to polls that can't be read", votes)
	if err := reactions.save(ctx, tx); err != nil {
		return err
	}
	return i.x.each("attachment", map[string]func(row) error{"zerver_attachment": func(r row) error {
		path, in := r.text("path_id"), read[[]int64](r, "messages")
		if *r.problem != nil {
			return nil
		}
		// Whoever reads the message can open the file, so the message has to name it. The third
		// part of the address is random, and no other file has it.
		var there bool
		var tied int
		err := tx.QueryRow(ctx, `WITH tied AS (INSERT INTO message_files (message_id, file_id) SELECT m.message_id, f.id FROM files f, messages m
				WHERE f.path = $1 AND m.message_id = ANY($2) AND position(split_part($1, '/', 3) IN m.content) > 0 RETURNING 1)
			SELECT EXISTS (SELECT FROM files WHERE path = $1), (SELECT count(*) FROM tied)`, path, in).Scan(&there, &tied)
		if there {
			i.state.leave("messages that don't name the file which the export has for them", len(in)-tied)
		}
		return private(err)
	}})
}
