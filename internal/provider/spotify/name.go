package spotify

import (
	"context"
	"encoding/json"
	"os"
	"strings"
)

// savedName is the last display name Spotify gave, kept with the account it
// belongs to: /v1/me is often rate limited when the daemon starts.
type savedName struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// namedProfile is premiumProfile with the saved name of account id when Spotify
// gave none.
func (p *Spotify) namedProfile(ctx context.Context, id string, accessToken func(context.Context) (string, error)) (accountProfile, error) {
	profile, err := p.premiumProfile(ctx, accessToken)
	if profile.DisplayName == "" {
		profile.DisplayName = p.readName(id)
	}
	return profile, err
}

// readName returns the saved name of account id, or "" when there is none.
func (p *Spotify) readName(id string) string {
	body, err := os.ReadFile(p.namePath)
	if err != nil {
		return ""
	}
	var saved savedName
	if json.Unmarshal(body, &saved) != nil || id == "" || !strings.EqualFold(saved.ID, id) {
		return ""
	}
	return saved.Name
}

// keepNameLocked saves the name of a profile Spotify answered. Callers hold
// p.mu with the session installed, so a sign-out removes the file after it.
func (p *Spotify) keepNameLocked(profile accountProfile) {
	if profile.ID == "" || profile.DisplayName == "" || p.readName(profile.ID) == profile.DisplayName {
		return
	}
	body, err := json.Marshal(savedName{ID: profile.ID, Name: profile.DisplayName})
	if err == nil {
		err = atomicWrite(p.namePath, append(body, '\n'), 0o600)
	}
	if err != nil {
		p.log.Warn("Spotify account name was not saved", "error", err)
	}
}

// personName drops the all-digit ID Spotify repeats as the display name of
// some accounts. An older account's ID is a name its owner chose, so it stays.
func personName(profile accountProfile) string {
	name := strings.TrimSpace(profile.DisplayName)
	if name == profile.ID && strings.Trim(name, "0123456789") == "" {
		return ""
	}
	return name
}

// knownName is nil while Spotify has not said what the account is called.
func knownName(name string) *string {
	if name == "" {
		return nil
	}
	return &name
}
