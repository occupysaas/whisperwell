package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/occupysaas/whisperwell/internal/api"
)

const (
	// Someone is waiting to be signed in.
	userinfoTime = 5 * time.Second
	userinfoSize = 1 << 20
)

// groupsMatter says whether someone who signs in through p can join or leave
// groups by it. followGroups decides again, under lock.
func (o *openID) groupsMatter(ctx context.Context, p *provider) (is bool, err error) {
	err = o.accounts.DB.QueryRow(ctx, `SELECT groups_provider = $1
			AND (administrator_groups <> '{}' OR EXISTS (SELECT FROM provider_groups))
		FROM sign_in_settings`, p.ID).Scan(&is)
	return is, err
}

// askGroups asks the provider's userinfo endpoint for groups that the ID token
// didn't have. If that fails, person still has none, and the reason.
func (p *endpoints) askGroups(ctx context.Context, person *identity, accessToken, groupsClaim string) {
	claims, err := p.askUserinfo(ctx, accessToken)
	if err != nil {
		slog.Warn("The OpenID userinfo endpoint could not be used", "reason", err)
		person.groupsProblem = api.ProviderSettingsGroupsProblemUserinfo
		return
	}
	// Someone could otherwise get the groups of another person.
	if claims["sub"] != person.subject {
		person.groupsProblem = api.ProviderSettingsGroupsProblemPerson
		return
	}
	person.readGroups(claims, groupsClaim)
}

func (p *endpoints) askUserinfo(ctx context.Context, accessToken string) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, userinfoTime)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.userinfo, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	res, err := providerHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, userinfoSize+1))
	if err != nil {
		return nil, err
	}
	if len(body) > userinfoSize {
		return nil, errors.New("the answer is too long")
	}
	var claims map[string]any
	if json.Unmarshal(body, &claims) != nil {
		return nil, errors.New("the answer is not a JSON object")
	}
	return claims, nil
}
