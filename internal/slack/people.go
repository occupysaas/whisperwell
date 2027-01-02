package slack

import (
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func init() {
	methods["api.test"] = func(c *call) (answer, error) {
		if name := c.args["error"]; name != "" {
			return nil, fail(name)
		}
		delete(c.args, "token")
		return answer{"args": c.args}, nil
	}
	methods["auth.test"] = authTest
	methods["auth.revoke"] = func(c *call) (answer, error) {
		if c.on("test") {
			return answer{"revoked": false}, nil
		}
		return answer{"revoked": true}, c.Auth.EndKey(c.r.Context(), c.user)
	}
	methods["team.info"] = teamInfo
	methods["usergroups.list"] = groupList
	methods["usergroups.users.list"] = groupUsers
	methods["emoji.list"] = emojiList
	methods["bots.info"] = botInfo
	methods["users.info"] = userInfo
	methods["users.list"] = userList
	methods["users.lookupByEmail"] = userByEmail
	methods["users.profile.get"] = userProfile
	methods["users.getPresence"] = userPresence
	methods["users.setPresence"] = setPresence
}

// person is what we need of our API's users.
type person struct {
	ID      int64   `json:"user_id"`
	Name    string  `json:"full_name"`
	Email   *string `json:"delivery_email"`
	Role    int     `json:"role"`
	Active  bool    `json:"is_active"`
	Bot     bool    `json:"is_bot"`
	Joined  string  `json:"date_joined"`
	Zone    string  `json:"timezone"`
	Picture string  `json:"avatar_url"`
	Version int     `json:"avatar_version"`
}

// An organization has no name of its own here.
const teamName = "Whisperwell"

var teamID = ID(Team, 1)

func authTest(c *call) (answer, error) {
	out := answer{"url": c.site() + "/", "team": teamName, "user": handle(c.user.DisplayName), "team_id": teamID, "user_id": ID(Person, c.user.ID), "is_enterprise_install": false}
	if c.user.BotType != 0 {
		out["bot_id"] = ID(Bot, c.user.ID)
	}
	return out, nil
}

func teamInfo(c *call) (answer, error) {
	if id := c.args["team"]; id != "" && id != teamID {
		return nil, fail("team_not_found")
	}
	domain := ""
	if at, err := url.Parse(c.site()); err == nil {
		domain = at.Hostname()
	}
	return answer{"team": answer{"id": teamID, "name": teamName, "domain": domain, "url": c.site() + "/", "email_domain": ""}}, nil
}

// handle is a short name, which accounts here don't have.
func handle(name string) string {
	return strings.Join(strings.Fields(strings.ToLower(name)), ".")
}

func (c *call) address(path string) string {
	if strings.HasPrefix(path, "/") {
		return c.site() + path
	}
	return path
}

func (c *call) profile(p person) answer {
	out := answer{"real_name": p.Name, "real_name_normalized": p.Name, "display_name": p.Name, "display_name_normalized": p.Name, "team": teamID, "title": "", "phone": "", "status_text": "", "status_emoji": "", "status_expiration": 0}
	for _, size := range []string{"24", "32", "48", "72", "192", "512"} {
		out["image_"+size] = c.address(p.Picture)
	}
	first, last, _ := strings.Cut(p.Name, " ")
	out["first_name"], out["last_name"] = first, strings.TrimSpace(last)
	if p.Email != nil && !p.Bot {
		out["email"] = *p.Email
	}
	if p.Bot {
		out["bot_id"], out["api_app_id"] = ID(Bot, p.ID), ID(App, p.ID)
	}
	return out
}

func (c *call) show(p person) answer {
	joined, _ := time.Parse("2006-01-02T15:04-07:00", p.Joined)
	out := answer{"id": ID(Person, p.ID), "team_id": teamID, "name": handle(p.Name), "real_name": p.Name, "deleted": !p.Active, "profile": c.profile(p),
		"is_bot": p.Bot, "is_app_user": false, "updated": joined.Unix(), "is_email_confirmed": !p.Bot}
	if !p.Active {
		return out
	}
	out["is_admin"], out["is_owner"], out["is_primary_owner"] = p.Role <= 200, p.Role == 100, false
	out["is_restricted"], out["is_ultra_restricted"] = p.Role == 600, false
	if zone, err := time.LoadLocation(p.Zone); err == nil && p.Zone != "" {
		short, offset := time.Now().In(zone).Zone()
		out["tz"], out["tz_label"], out["tz_offset"] = p.Zone, short, offset
	}
	return out
}

// person finds someone by Slack's identifier.
func (c *call) person(id string) (person, error) {
	kind, n, ok := ReadID(id)
	if !ok || kind != Person {
		return person{}, fail("user_not_found")
	}
	var out struct{ User person }
	err := c.do("get-user", map[string]string{"user_id": num(n)}, nil, &out)
	return out.User, instead(err, "user_not_found")
}

func userInfo(c *call) (answer, error) {
	p, err := c.person(c.args["user"])
	if err != nil {
		return nil, err
	}
	return answer{"user": c.show(p)}, nil
}

func userByEmail(c *call) (answer, error) {
	var out struct{ User person }
	err := c.do("get-user-by-email", map[string]string{"email": c.args["email"]}, nil, &out)
	if err != nil {
		return nil, instead(err, "users_not_found")
	}
	if !out.User.Active || out.User.Bot {
		return nil, fail("users_not_found")
	}
	return answer{"user": c.show(out.User)}, nil
}

func userList(c *call) (answer, error) {
	limit, after, err := c.page(1000, 1000)
	if err != nil {
		return nil, err
	}
	from, err := numbers(after)
	if err != nil {
		return nil, err
	}
	rows, err := c.DB.Query(c.r.Context(), "SELECT user_id FROM users WHERE server_bot IS NULL AND user_id > $1 ORDER BY user_id LIMIT $2", from, limit+1)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	next := ""
	if len(ids) > limit {
		ids = ids[:limit]
		next = num(ids[limit-1])
	}
	var out struct{ Members []person }
	if err := c.do("get-users", nil, map[string]string{"user_ids": text(append([]int64{}, ids...))}, &out); err != nil {
		return nil, err
	}
	members := []answer{}
	for _, p := range out.Members {
		members = append(members, c.show(p))
	}
	return answer{"members": members, "cache_ts": time.Now().Unix(), "response_metadata": more(next)}, nil
}

func userProfile(c *call) (answer, error) {
	id := c.args["user"]
	if id == "" {
		id = ID(Person, c.user.ID)
	}
	p, err := c.person(id)
	if err != nil {
		return nil, err
	}
	profile := c.profile(p)
	if !p.Bot && p.Active {
		var out struct {
			Status struct {
				Text string `json:"status_text"`
				Name string `json:"emoji_name"`
				Code string `json:"emoji_code"`
				Kind string `json:"reaction_type"`
			}
		}
		err := c.do("get-user-status", map[string]string{"user_id": num(p.ID)}, nil, &out)
		if err = instead(err, "hidden"); err != nil && !errors.As(err, &failure{}) {
			return nil, err
		}
		profile["status_text"] = out.Status.Text
		if out.Status.Name != "" {
			profile["status_emoji"] = ":" + reactionName(out.Status.Name, out.Status.Code, out.Status.Kind) + ":"
		}
	}
	return answer{"profile": profile}, nil
}

func botInfo(c *call) (answer, error) {
	if c.args["bot"] == "" {
		return answer{}, nil
	}
	kind, n, ok := ReadID(c.args["bot"])
	if !ok || kind != Bot {
		return nil, fail("bot_not_found")
	}
	p, err := c.person(ID(Person, n))
	if err != nil || !p.Bot {
		if err == nil || errors.As(err, &failure{}) {
			err = fail("bot_not_found")
		}
		return nil, err
	}
	joined, _ := time.Parse("2006-01-02T15:04-07:00", p.Joined)
	picture := c.address(p.Picture)
	return answer{"bot": answer{"id": ID(Bot, n), "app_id": ID(App, n), "user_id": ID(Person, n), "name": p.Name, "deleted": !p.Active, "updated": joined.Unix(),
		"icons": answer{"image_36": picture, "image_48": picture, "image_72": picture}}}, nil
}

func userPresence(c *call) (answer, error) {
	id := c.args["user"]
	if id == "" {
		id = ID(Person, c.user.ID)
	}
	p, err := c.person(id)
	if err != nil {
		return nil, err
	}
	presence := "away"
	if !p.Bot {
		var out struct {
			Presence struct{ Aggregated struct{ Status string } }
		}
		err := c.do("get-user-presence", map[string]string{"user_id_or_email": num(p.ID)}, nil, &out)
		if err = instead(err, "hidden"); err != nil && !errors.As(err, &failure{}) {
			return nil, err
		}
		if out.Presence.Aggregated.Status == "active" {
			presence = "active"
		}
	}
	return answer{"presence": presence}, nil
}

func setPresence(c *call) (answer, error) {
	on := c.args["presence"] == "auto"
	if !on && c.args["presence"] != "away" {
		return nil, fail("invalid_presence")
	}
	if c.user.BotType != 0 {
		c.warned = append(c.warned, "bots have no presence on this server")
		return answer{}, nil
	}
	return answer{}, c.do("update-settings", nil, map[string]string{"presence_enabled": text(on)}, nil)
}

func groupList(c *call) (answer, error) {
	var out struct {
		Groups []struct {
			ID          int64
			Name        string
			Description string
			Creator     *int64 `json:"creator_id"`
			Created     *int64 `json:"date_created"`
			System      bool   `json:"is_system_group"`
			Off         bool   `json:"deactivated"`
		} `json:"user_groups"`
	}
	if err := c.do("get-user-groups", nil, map[string]string{"include_deactivated_groups": text(c.on("include_disabled"))}, &out); err != nil {
		return nil, err
	}
	groups := []answer{}
	for _, g := range out.Groups {
		if g.System {
			continue // such as all administrators, which Slack doesn't have
		}
		one := answer{"id": ID(Usergroup, g.ID), "team_id": teamID, "is_usergroup": true, "is_external": false, "name": g.Name, "handle": handle(g.Name), "description": g.Description, "date_delete": 0}
		if g.Creator != nil {
			one["created_by"] = ID(Person, *g.Creator)
		}
		if g.Created != nil {
			one["date_create"], one["date_update"] = *g.Created, *g.Created
		}
		if g.Off {
			one["date_delete"] = one["date_update"] // when isn't known here
		}
		if !g.Off && (c.on("include_users") || c.on("include_count")) {
			users, err := c.groupPeople(g.ID)
			if err != nil {
				return nil, err
			}
			if one["user_count"] = len(users); c.on("include_users") {
				one["users"] = users
			}
		}
		groups = append(groups, one)
	}
	return answer{"usergroups": groups}, nil
}

func (c *call) groupPeople(id int64) ([]string, error) {
	var out struct{ Members []int64 }
	err := c.do("get-user-group-members", map[string]string{"user_group_id": num(id)}, nil, &out)
	users := []string{}
	for _, one := range out.Members {
		users = append(users, ID(Person, one))
	}
	return users, err
}

func groupUsers(c *call) (answer, error) {
	kind, n, ok := ReadID(c.args["usergroup"])
	if !ok || kind != Usergroup {
		return nil, fail("no_such_subteam")
	}
	users, err := c.groupPeople(n)
	return answer{"users": users}, instead(err, "no_such_subteam")
}

func emojiList(c *call) (answer, error) {
	var out struct {
		Emoji map[string]struct {
			Name string
			URL  string `json:"source_url"`
			Off  bool   `json:"deactivated"`
		}
	}
	if err := c.do("get-custom-emoji", nil, nil, &out); err != nil {
		return nil, err
	}
	all := map[string]string{}
	for _, one := range out.Emoji {
		if !one.Off {
			all[one.Name] = c.address(one.URL)
		}
	}
	return answer{"emoji": all, "cache_ts": num(time.Now().Unix())}, nil
}
