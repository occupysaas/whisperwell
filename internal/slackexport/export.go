// Package slackexport writes what an export from Slack has as an export from Zulip, which
// package imports reads.
//
// Adapted from Zulip: zerver/data_import/slack.py and zerver/data_import/import_util.py, commit
// 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: Go, without Slack's API, and only what our import reads.
package slackexport

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/occupysaas/whisperwell/internal/mrkdwn"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
)

// archive is Slack's file. Nothing of it is unpacked.
type archive struct {
	files map[string]*zip.File
	days  []string // the files with messages, such as general/2024-05-22.json, by day
}

const (
	most    = 200 << 20 // for one file of the archive, unpacked
	mostAll = 200 << 30
)

var day = regexp.MustCompile(`^[^/]+/\d{4}-\d{2}-\d{2}\.json$`)

func read(z *zip.Reader) (*archive, error) {
	a := &archive{files: map[string]*zip.File{}}
	total := uint64(0)
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		a.files[f.Name] = f
		if day.MatchString(f.Name) {
			a.days = append(a.days, f.Name)
		}
		total += min(f.UncompressedSize64, mostAll)
		if total > mostAll {
			return nil, errors.New("the archive is too large")
		}
	}
	if a.files["channels.json"] == nil || a.files["users.json"] == nil {
		return nil, errors.New("this doesn't look like an export from Slack: it has no channels.json or no users.json")
	}
	slices.SortFunc(a.days, func(x, y string) int {
		return strings.Compare(path.Base(x)+"/"+x, path.Base(y)+"/"+y)
	})
	return a, nil
}

// json reads one file. One that isn't there is empty.
func (a *archive) json(name string, into any) error {
	f := a.files[name]
	if f == nil {
		return nil
	}
	r, err := f.Open()
	if err != nil {
		return fmt.Errorf("open %s: %w", name, err)
	}
	defer func() { _ = r.Close() }()
	data, err := io.ReadAll(io.LimitReader(r, most+1))
	if err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}
	if len(data) > most {
		return fmt.Errorf("%s is too large", name)
	}
	if err := json.Unmarshal(data, into); err != nil {
		// The error could have people's data.
		return fmt.Errorf("%s isn't what Slack writes", name)
	}
	return nil
}

type user struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	RealName     string  `json:"real_name"`
	Deleted      bool    `json:"deleted"`
	Zone         string  `json:"tz"`
	Administers  bool    `json:"is_admin"`
	Owner        bool    `json:"is_owner"`
	FirstOwner   bool    `json:"is_primary_owner"`
	Guest        bool    `json:"is_restricted"`
	ChannelGuest bool    `json:"is_ultra_restricted"`
	Bot          bool    `json:"is_bot"`
	Profile      profile `json:"profile"`
}

type profile struct {
	RealName    string `json:"real_name"`
	DisplayName string `json:"display_name"`
	Name        string `json:"name"`
	Email       string `json:"email"`
	Title       string `json:"title"`
	Phone       string `json:"phone"`
	Hash        string `json:"avatar_hash"`
	Original    string `json:"image_original"`
	Large       string `json:"image_512"`
	Small       string `json:"image_192"`
	BotID       string `json:"bot_id"`
}

type channel struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Created  float64  `json:"created"`
	Creator  string   `json:"creator"`
	Archived bool     `json:"is_archived"`
	General  bool     `json:"is_general"`
	Members  []string `json:"members"`
	Topic    about    `json:"topic"`
	Purpose  about    `json:"purpose"`
}

type about struct {
	Value string `json:"value"`
}

type message struct {
	mrkdwn.Message
	Type        string     `json:"type"`
	Subtype     string     `json:"subtype"`
	User        string     `json:"user"`
	BotID       string     `json:"bot_id"`
	Username    string     `json:"username"`
	BotProfile  *profile   `json:"bot_profile"`
	UserProfile *profile   `json:"user_profile"`
	Time        string     `json:"ts"`
	Thread      string     `json:"thread_ts"`
	Files       []file     `json:"files"`
	File        *file      `json:"file"`
	Comment     *comment   `json:"comment"`
	Reactions   []reaction `json:"reactions"`

	in *spot
}

type comment struct {
	User string `json:"user"`
}

type file struct {
	ID      string  `json:"id"`
	User    string  `json:"user"`
	Name    string  `json:"name"`
	Title   string  `json:"title"`
	Kind    string  `json:"mimetype"`
	Mode    string  `json:"mode"`
	Access  string  `json:"file_access"`
	Address string  `json:"url_private"`
	Outside string  `json:"external_url"`
	Page    string  `json:"permalink"`
	Size    int64   `json:"size"`
	Created float64 `json:"timestamp"`
}

type reaction struct {
	Name  string   `json:"name"`
	Users []string `json:"users"`
}
