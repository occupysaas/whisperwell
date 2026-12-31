// Adapted from Zulip: zerver/lib/external_accounts.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go.

package people

// account is a site where people have an account. Administrators choose one, and get
// its name, hint and address with it.
type account struct {
	Text    string `json:"text"`
	Pattern string `json:"url_pattern"`
	Name    string `json:"name"`
	Hint    string `json:"hint"`
}

// Accounts are the sites that programs offer, by what they're called in the API.
var Accounts = map[string]account{
	"atlassian": {"Atlassian", "", "Atlassian account ID", ""},
	"behance":   {"Behance", "https://www.behance.net/%(username)s", "Behance username", ""},
	"bitbucket": {"Bitbucket", "https://bitbucket.org/%(username)s", "Bitbucket username", ""},
	"bluesky":   {"Bluesky", "https://bsky.app/profile/%(username)s", "Bluesky handle", ""},
	"codeberg":  {"Codeberg", "https://codeberg.org/%(username)s", "Codeberg username", ""},
	"discord":   {"Discord", "", "Discord tag", ""},
	"dribbble":  {"Dribbble", "https://dribbble.com/%(username)s", "Dribbble username", ""},
	"facebook":  {"Facebook", "https://www.facebook.com/%(username)s", "Facebook username", ""},
	"github":    {"GitHub", "https://github.com/%(username)s", "GitHub username", ""},
	"gitlab":    {"GitLab", "https://gitlab.com/%(username)s", "GitLab username", ""},
	"instagram": {"Instagram", "https://www.instagram.com/%(username)s", "Instagram username", ""},
	"linkedin":  {"LinkedIn", "https://www.linkedin.com/in/%(username)s", "LinkedIn profile name", ""},
	"mastodon":  {"Mastodon", "%(username)s", "Mastodon profile", "The full URL to your profile"},
	"medium":    {"Medium", "https://%(username)s.medium.com", "Medium username", ""},
	"pinterest": {"Pinterest", "https://www.pinterest.com/%(username)s", "Pinterest username", ""},
	"reddit":    {"Reddit", "https://www.reddit.com/user/%(username)s", "Reddit username", ""},
	"snapchat":  {"Snapchat", "https://www.snapchat.com/@%(username)s", "Snapchat username", ""},
	"threads":   {"Threads", "https://www.threads.com/@%(username)s", "Threads username", ""},
	"tiktok":    {"TikTok", "https://www.tiktok.com/@%(username)s", "TikTok username", ""},
	"twitch":    {"Twitch", "https://www.twitch.tv/%(username)s", "Twitch username", ""},
	"x":         {"X", "https://x.com/%(username)s", "X username", ""},
	"youtube":   {"YouTube", "https://www.youtube.com/%(username)s", "YouTube handle", ""},
}
