// Adapted from Zulip: zerver/views/auth.py, commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: translated to Go, with Whisperwell's ways to sign in
// and its own version.

package zulipapi

import (
	"strings"

	"github.com/occupysaas/whisperwell/internal/auth"
)

// The version of Zulip whose API this is. docs/upstream.md names it too.
const (
	zulipVersion = "13.5"
	featureLevel = 517
)

// Versions are what programs look at before anything else.
func Versions() map[string]any {
	return map[string]any{
		"zulip_version":       zulipVersion,
		"zulip_merge_base":    "", // as in Zulip's releases
		"zulip_feature_level": featureLevel,
	}
}

// ServerSettings adds the operation that tells programs what they are talking to.
func (a *API) ServerSettings(version string) {
	a.Handle("get-server-settings", func(c *Call) (any, error) {
		passwords, providers, err := a.Auth.SignInMethods(c.Request.Context(), a.Auth.DB)
		if err != nil {
			return nil, err
		}
		external := []map[string]any{}
		for _, p := range providers {
			start := auth.StartAddress(p.Id)
			external = append(external, map[string]any{
				"name": "oidc:" + p.Id, "display_name": p.Name, "display_icon": nil, "login_url": start, "signup_url": start,
			})
		}
		methods := map[string]bool{"password": passwords, "email": passwords, "openid connect": len(providers) > 0}
		for _, other := range []string{"dev", "ldap", "remoteuser", "github", "azuread", "gitlab", "google", "apple", "saml", "discord"} {
			methods[other] = false
		}
		site := a.Auth.Origin(c.Request)
		agent, _, _ := strings.Cut(c.Request.UserAgent(), "/")
		return map[string]any{
			"authentication_methods":          methods,
			"external_authentication_methods": external,
			"zulip_version":                   zulipVersion,
			"zulip_merge_base":                "", // as in Zulip's releases
			"zulip_feature_level":             featureLevel,
			"whisperwell_version":             version,
			"push_notifications_enabled":      false,
			"is_incompatible":                 agent == "ZulipInvalid",
			"email_auth_enabled":              passwords,
			"require_email_format_usernames":  true,
			"realm_url":                       site,
			"realm_uri":                       site,
			// W4 lets administrators choose these.
			"realm_name":                      "Whisperwell",
			"realm_icon":                      site + "/icon.svg",
			"realm_description":               "",
			"realm_web_public_access_enabled": false,
		}, nil
	})
}
