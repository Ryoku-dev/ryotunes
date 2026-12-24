package widgets

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

type hubPhone struct{ ID, Name string }

var videoID = regexp.MustCompile(`^[a-zA-Z0-9_-]{11}$`)

func canHandoff(e *env.Env, track model.Track) bool {
	if e.Store == nil || e.Go == nil || track.IsUpload || !(strings.HasPrefix(track.VideoID, "LOCAL:/") || videoID.MatchString(track.VideoID)) {
		return false
	}
	current := e.Store.Snapshot().Playback
	return !current.Paused && current.Now != nil && !current.Now.IsUpload && current.Now.VideoID == track.VideoID
}

func readPhones(e *env.Env) <-chan []hubPhone {
	result := make(chan []hubPhone, 1)
	e.Go(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		raw, err := exec.CommandContext(ctx, "ryoku-hub", "mobile", "status").Output()
		var status struct{ Devices []hubPhone }
		if err == nil && json.Unmarshal(raw, &status) == nil {
			result <- status.Devices
		}
	})
	return result
}

func (m *ItemMenu) handoffEntries(e *env.Env, track model.Track) []menuEntry {
	select {
	case m.paired = <-m.phones:
		m.phones = nil
	default:
	}
	phones := m.paired
	if len(phones) == 0 {
		phones = []hubPhone{{}}
	}
	entries := make([]menuEntry, 0, len(phones))
	for _, phone := range phones {
		label := i18n.T("Continue on phone")
		if len(phones) > 1 {
			label = i18n.Tf("Continue on %s", phone.Name)
		}
		entries = append(entries, menuItem(look.Icon.Share, label, func() {
			if !canHandoff(e, track) {
				return
			}
			e.Go(func(ctx context.Context) {
				ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
				defer cancel()
				args := []string{"mobile", "tune"}
				if phone.ID != "" {
					args = append(args, phone.ID)
				}
				err := exec.CommandContext(ctx, "ryoku-hub", args...).Run()
				if e.Toast == nil {
					return
				}
				switch {
				case errors.Is(err, exec.ErrNotFound):
					e.Toast(i18n.T("Install Ryoku Hub to continue on your phone."), env.ToastError)
				case err != nil:
					e.Toast(i18n.T("Check pairing and enable Music, Files and Controls in Super + K → Phone."), env.ToastError)
				default:
					e.Toast(i18n.T("Tap Continue in Ryoku Hub on your phone."), env.ToastSuccess)
				}
			})
		}))
	}
	return entries
}
