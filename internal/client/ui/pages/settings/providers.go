package settings

import (
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

func (p *page) layoutAccount(gtx layout.Context, e *env.Env, snapshot state.State) layout.Dimensions {
	return p.settingRows(gtx,
		p.youtubeRow(e, snapshot),
		p.youtubeIdentitiesRow(e),
		p.spotifyRow(e, snapshot),
		p.soundCloudRow(e, snapshot),
		p.tidalRow(e, snapshot),
		func(gtx layout.Context) layout.Dimensions {
			return p.accounts.more.layout(gtx, e.Th, i18n.T("More options"), func(gtx layout.Context) layout.Dimensions {
				return p.foldRows(gtx, p.tidalHiResRow(e, snapshot), p.tidalCredentialsRow(e))
			})
		})
}

func (p *page) youtubeRow(e *env.Env, snapshot state.State) layout.Widget {
	flow := snapshot.AuthFlows[model.ProviderYouTube]
	detail, tone, claim := i18n.T("Sign in to sync your YouTube Music library."), palette.Idle, i18n.T("Not signed in")
	switch {
	case snapshot.Auth.SignedIn:
		detail = valueOr(snapshot.Auth.Name, "YouTube Music")
		if handle := valueOr(snapshot.Auth.Handle, ""); handle != "" {
			detail += " · " + handle
		}
		tone, claim = palette.Alive, i18n.T("Connected")
	case flow.Error != "":
		detail, tone, claim = flow.Error, palette.Failed, i18n.T("Failed")
	case flow.Waiting:
		detail, tone, claim = i18n.T("Waiting for your browser"), palette.Becoming, i18n.T("Waiting")
	}
	return p.settingRow(e.Th, "YouTube Music", detail, func(gtx layout.Context) layout.Dimensions {
		return accountControl(gtx, e, tone, claim, func(gtx layout.Context) layout.Dimensions {
			if snapshot.Auth.SignedIn {
				p.accounts.youtubeSignOut.Kind, p.accounts.youtubeSignOut.Small, p.accounts.youtubeSignOut.Label = kit.PlaqueQuiet, true, i18n.T("Sign out")
				if p.accounts.youtubeSignOut.Clicked(gtx) {
					confirmSignOut(e, "YouTube Music", func() {
						callNull(e, protocol.MethodSignOut, protocol.Null{}, i18n.T("Could not sign out"), nil)
					})
				}
				return p.accounts.youtubeSignOut.Layout(gtx, e.Th.Theme)
			}
			if flow.Waiting || flow.URL != "" {
				return p.layoutAuthFlow(gtx, e, model.ProviderYouTube, flow, &p.accounts.youtubeFlow)
			}
			return providerButton(gtx, e, &p.accounts.youtubeSignIn, kit.PlaqueQuiet, i18n.T("Sign in with Google"), func() {
				act.SignIn(e, model.ProviderYouTube)
			})
		})
	})
}

func (p *page) youtubeIdentitiesRow(e *env.Env) layout.Widget {
	detail := i18n.T("Sign in to see the channels on this account.")
	if len(p.identities) == 1 {
		detail = i18n.T("This account has a single channel.")
	} else if len(p.identities) > 1 {
		detail = i18n.T("Choose which YouTube channel Ryotunes uses.")
	}
	return p.settingRow(e.Th, i18n.T("YouTube channel"), detail, func(gtx layout.Context) layout.Dimensions {
		if len(p.identities) < 2 {
			return layout.Dimensions{}
		}
		labels := make([]string, len(p.identities))
		selected := 0
		for i, identity := range p.identities {
			labels[i] = identity.Name
			if identity.Handle != nil && *identity.Handle != "" {
				labels[i] += " " + *identity.Handle
			}
			if identity.Selected {
				selected = i
			}
		}
		dims := p.accounts.identity.Layout(gtx, e.Th, e.Overlays, labels, selected)
		if changed, ok := p.accounts.identity.Changed(); ok {
			identity := p.identities[changed]
			act.Call[model.Account](e, protocol.MethodSwitchAccount, protocol.SwitchAccountParams{SelectionKey: identity.SelectionKey}, func(_ model.Account, err error) {
				if err != nil {
					toastError(e, err, i18n.T("Could not switch channel"))
				}
			})
		}
		return dims
	})
}

func (p *page) spotifyRow(e *env.Env, snapshot state.State) layout.Widget {
	flow := snapshot.AuthFlows[model.ProviderSpotify]
	tone, claim, detail := palette.Idle, i18n.T("Not signed in"), i18n.T("Sign in to browse and play Spotify.")
	switch {
	case snapshot.Spotify.SignedIn:
		tone, claim = palette.Alive, i18n.T("Connected")
		detail = spotifyDetail(snapshot.Spotify)
	case flow.Error != "":
		tone, claim, detail = palette.Failed, i18n.T("Failed"), flow.Error
	case flow.Waiting:
		tone, claim, detail = palette.Becoming, i18n.T("Waiting"), i18n.T("Waiting for your browser")
	case snapshot.Spotify.Error != "":
		tone, claim, detail = palette.Failed, i18n.T("Failed"), snapshot.Spotify.Error
	}
	return p.settingRow(e.Th, "Spotify", detail, func(gtx layout.Context) layout.Dimensions {
		return accountControl(gtx, e, tone, claim, func(gtx layout.Context) layout.Dimensions {
			if snapshot.Spotify.SignedIn {
				return providerButton(gtx, e, &p.accounts.spotifySignOut, kit.PlaqueQuiet, i18n.T("Sign out"), func() {
					confirmSignOut(e, "Spotify", func() { callProviderSignOut(e, protocol.MethodSpotifySignOut) })
				})
			}
			if flow.Waiting || flow.URL != "" {
				return p.layoutAuthFlow(gtx, e, model.ProviderSpotify, flow, &p.accounts.spotifyFlow)
			}
			return providerButton(gtx, e, &p.accounts.spotifySignIn, kit.PlaqueQuiet, i18n.T("Sign in"), func() {
				act.SignIn(e, model.ProviderSpotify)
			})
		})
	})
}

func (p *page) soundCloudRow(e *env.Env, snapshot state.State) layout.Widget {
	flow := snapshot.AuthFlows[model.ProviderSoundCloud]
	tone, claim := palette.Idle, i18n.T("Guest access")
	detail := i18n.T("No account needed · SoundCloud's public catalogue plays for everyone.")
	switch {
	case snapshot.SoundCloud.SignedIn:
		tone, claim, detail = palette.Alive, i18n.T("Connected"), valueOr(snapshot.SoundCloud.Name, "SoundCloud")
	case flow.Error != "":
		tone, claim, detail = palette.Failed, i18n.T("Failed"), flow.Error
	case flow.Waiting:
		tone, claim, detail = palette.Becoming, i18n.T("Waiting"), i18n.T("Waiting for your browser")
	case snapshot.SoundCloud.Error != "":
		tone, claim, detail = palette.Failed, i18n.T("Failed"), snapshot.SoundCloud.Error
	case snapshot.SoundCloud.Flow == "expired":
		tone, claim, detail = palette.Attention, i18n.T("Expired"), i18n.T("No SoundCloud sign-in was completed.")
	}
	return p.settingRow(e.Th, "SoundCloud", detail, func(gtx layout.Context) layout.Dimensions {
		return accountControl(gtx, e, tone, claim, func(gtx layout.Context) layout.Dimensions {
			if snapshot.SoundCloud.SignedIn {
				return providerButton(gtx, e, &p.accounts.soundCloudSignOut, kit.PlaqueQuiet, i18n.T("Sign out"), func() {
					confirmSignOut(e, "SoundCloud", func() { callProviderSignOut(e, protocol.MethodSoundCloudSignOut) })
				})
			}
			if flow.Waiting || flow.URL != "" {
				return p.layoutAuthFlow(gtx, e, model.ProviderSoundCloud, flow, &p.accounts.soundCloudFlow)
			}
			return providerButton(gtx, e, &p.accounts.soundCloudSignIn, kit.PlaqueQuiet, i18n.T("Sign in"), func() {
				act.SignIn(e, model.ProviderSoundCloud)
			})
		})
	})
}

func (p *page) tidalRow(e *env.Env, snapshot state.State) layout.Widget {
	flow := snapshot.AuthFlows[model.ProviderTidal]
	tone, claim, detail := palette.Idle, i18n.T("Not signed in"), i18n.T("TIDAL has no guest catalogue · sign in to browse and play.")
	switch {
	case snapshot.Tidal.SignedIn:
		tone, claim, detail = palette.Alive, i18n.T("Connected"), valueOr(snapshot.Tidal.Name, "TIDAL")
		if snapshot.Tidal.Quality != nil && *snapshot.Tidal.Quality != "" {
			detail += " · " + *snapshot.Tidal.Quality
		}
	case flow.Error != "":
		tone, claim, detail = palette.Failed, i18n.T("Failed"), flow.Error
	case flow.Waiting:
		tone, claim, detail = palette.Becoming, i18n.T("Waiting"), i18n.T("Waiting for your browser")
	case snapshot.Tidal.Error != "":
		tone, claim, detail = palette.Failed, i18n.T("Failed"), snapshot.Tidal.Error
	case snapshot.Tidal.HasCredentials:
		tone, claim = palette.Attention, i18n.T("Ready to sign in")
	}
	return p.settingRow(e.Th, "TIDAL", detail, func(gtx layout.Context) layout.Dimensions {
		return accountControl(gtx, e, tone, claim, func(gtx layout.Context) layout.Dimensions {
			if snapshot.Tidal.SignedIn {
				return providerButton(gtx, e, &p.accounts.tidalSignOut, kit.PlaqueQuiet, i18n.T("Sign out"), func() {
					confirmSignOut(e, "TIDAL", func() { callProviderSignOut(e, protocol.MethodTidalSignOut) })
				})
			}
			if flow.Waiting || flow.URL != "" {
				return p.layoutAuthFlow(gtx, e, model.ProviderTidal, flow, &p.accounts.tidalFlow)
			}
			return providerButton(gtx, e, &p.accounts.tidalSignIn, kit.PlaqueQuiet, i18n.T("Sign in"), func() {
				act.SignIn(e, model.ProviderTidal)
			})
		})
	})
}

// tidalHiResRow offers the second sign-in TIDAL asks for hi-res. It ends on a
// TIDAL page, not in Ryotunes, so the user brings that page's address back.
func (p *page) tidalHiResRow(e *env.Env, snapshot state.State) layout.Widget {
	detail := i18n.T("TIDAL keeps hi-res behind a second sign-in. Sign in, then paste the address of the page you end on, even if it shows an error.")
	if quality := snapshot.Tidal.Quality; quality != nil && *quality == "HI_RES_LOSSLESS" {
		detail = i18n.T("Hi-res is on.")
	}
	return p.settingRow(e.Th, i18n.T("TIDAL hi-res"), detail, func(gtx layout.Context) layout.Dimensions {
		c := &p.accounts
		c.tidalHiResAddress.field.Label, c.tidalHiResAddress.field.Placeholder = i18n.T("Address of the last page"), "https://tidal.com/android/login/auth?code=…"
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return providerButton(gtx, e, &c.tidalHiResOpen, kit.PlaqueQuiet, i18n.T("Open sign-in"), func() {
					act.Call[protocol.AuthFlowResult](e, protocol.MethodTidalHiResSignIn, protocol.Null{}, func(result protocol.AuthFlowResult, err error) {
						if err != nil {
							toastError(e, err, i18n.T("Could not start the TIDAL sign-in"))
							return
						}
						act.OpenURL(e, result.URL)
					})
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				look.EditKeys(gtx, &c.tidalHiResAddress.field.Editor)
				return c.tidalHiResAddress.field.Layout(gtx, e.Th.Theme)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return providerButton(gtx, e, &c.tidalHiResFinish, kit.PlaqueQuiet, i18n.T("Finish"), func() {
					params := protocol.TidalHiResParams{Address: c.tidalHiResAddress.field.Text()}
					act.Call[protocol.Null](e, protocol.MethodTidalFinishHiRes, params, func(_ protocol.Null, err error) {
						if err != nil {
							toastError(e, err, i18n.T("Could not finish the TIDAL sign-in"))
							return
						}
						c.tidalHiResAddress.field.Editor.SetText("")
					})
				})
			}),
		)
	})
}

func (p *page) tidalCredentialsRow(e *env.Env) layout.Widget {
	return p.settingRow(e.Th, i18n.T("TIDAL credentials"), i18n.T("Optional device and PKCE credentials for a custom TIDAL application."), func(gtx layout.Context) layout.Dimensions {
		p.accounts.tidalDeviceID.field.Label, p.accounts.tidalDeviceID.field.Placeholder = i18n.T("Device ID"), i18n.T("Device ID")
		p.accounts.tidalDeviceSecret.field.Label, p.accounts.tidalDeviceSecret.field.Placeholder = i18n.T("Device secret"), i18n.T("Device secret")
		p.accounts.tidalDeviceSecret.field.Secret = true
		p.accounts.tidalPKCEID.field.Label, p.accounts.tidalPKCEID.field.Placeholder = "PKCE ID", "PKCE ID"
		p.accounts.tidalSave.Kind, p.accounts.tidalSave.Small, p.accounts.tidalSave.Label = kit.PlaqueQuiet, true, i18n.T("Save credentials")
		if p.accounts.tidalSave.Clicked(gtx) {
			params := protocol.TidalCredentialsParams{
				DeviceID: new(strings.TrimSpace(p.accounts.tidalDeviceID.field.Text())), DeviceSecret: new(strings.TrimSpace(p.accounts.tidalDeviceSecret.field.Text())),
				PKCEID: new(strings.TrimSpace(p.accounts.tidalPKCEID.field.Text())),
			}
			act.Call[model.TidalStatus](e, protocol.MethodTidalSetCredentials, params, func(_ model.TidalStatus, err error) {
				if err != nil {
					toastError(e, err, i18n.T("Could not save TIDAL credentials"))
				}
			})
		}
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				look.EditKeys(gtx, &p.accounts.tidalDeviceID.field.Editor)
				return p.accounts.tidalDeviceID.field.Layout(gtx, e.Th.Theme)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				look.EditKeys(gtx, &p.accounts.tidalDeviceSecret.field.Editor)
				return p.accounts.tidalDeviceSecret.field.Layout(gtx, e.Th.Theme)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				look.EditKeys(gtx, &p.accounts.tidalPKCEID.field.Editor)
				return p.accounts.tidalPKCEID.field.Layout(gtx, e.Th.Theme)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.accounts.tidalSave.Layout(gtx, e.Th.Theme) }),
		)
	})
}

// confirmSignOut asks before signing out of a service.
func confirmSignOut(e *env.Env, service string, signOut func()) {
	confirm(e, i18n.Tf("Sign out of %s?", service), i18n.T("Ryotunes forgets this session until you sign in again."), i18n.T("Sign out"), signOut)
}

func providerButton(gtx layout.Context, e *env.Env, button *kit.Plaque, kind kit.PlaqueKind, label string, action func()) layout.Dimensions {
	button.Small = true
	button.Kind, button.Label = kind, label
	if button.Clicked(gtx) {
		action()
	}
	return button.Layout(gtx, e.Th.Theme)
}

func accountControl(gtx layout.Context, e *env.Env, tone palette.Tone, claim string, action layout.Widget) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(kit.Claim(e.Th.Theme, tone, claim)),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(action),
	)
}

func (p *page) layoutAuthFlow(gtx layout.Context, e *env.Env, provider model.Provider, flow state.AuthFlow, controls *authFlowControls) layout.Dimensions {
	controls.open.Kind, controls.open.Label, controls.open.Small = kit.PlaqueQuiet, i18n.T("Open again"), true
	controls.copy.Kind, controls.copy.Label, controls.copy.Small = kit.PlaqueQuiet, i18n.T("Copy link"), true
	controls.cancel.Kind, controls.cancel.Label, controls.cancel.Small = kit.PlaqueQuiet, i18n.T("Cancel"), true
	if flow.URL != "" && controls.open.Clicked(gtx) {
		act.OpenURL(e, flow.URL)
	}
	if flow.URL != "" && controls.copy.Clicked(gtx) {
		act.CopyText(e, flow.URL, i18n.T("Link copied"))
	}
	if controls.cancel.Clicked(gtx) {
		act.Cancel(e, provider)
	}
	buttons := func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if flow.URL == "" {
					gtx = gtx.Disabled()
				}
				return controls.open.Layout(gtx, e.Th.Theme)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if flow.URL == "" {
					gtx = gtx.Disabled()
				}
				return controls.copy.Layout(gtx, e.Th.Theme)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return controls.cancel.Layout(gtx, e.Th.Theme)
			}),
		)
	}
	if flow.Code == "" {
		return buttons(gtx)
	}
	return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
		layout.Rigid(kit.Text(e.Th.Theme, e.Th.T.Mono, e.Th.R.Fg, flow.Code)),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(buttons),
	)
}

func callProviderSignOut(e *env.Env, method string) {
	act.Call[protocol.SignedOutResult](e, method, protocol.Null{}, func(_ protocol.SignedOutResult, err error) {
		if err != nil {
			toastError(e, err, i18n.T("Could not sign out"))
		}
	})
}

func valueOr(value *string, fallback string) string {
	if value != nil && *value != "" {
		return *value
	}
	return fallback
}

// spotifyDetail is the account line under the Spotify row: the name, then
// the plan only when it is known, so an unknown plan never reads as Premium.
func spotifyDetail(spotify state.SpotifyState) string {
	detail := valueOr(spotify.Name, "Spotify")
	if spotify.Premium != nil {
		if *spotify.Premium {
			detail += i18n.T(" · Premium")
		} else {
			detail += i18n.T(" · Spotify Premium is needed to play.")
		}
	}
	return detail
}
