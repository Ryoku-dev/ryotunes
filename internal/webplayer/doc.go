// Package webplayer plays Spotify songs through Spotify's own web player, for
// accounts and songs whose audio key Spotify refuses to go-librespot. It runs
// one headless Chromium that can reach Spotify and nothing else, is driven
// over a private pipe instead of a debugging port, and closes when idle.
package webplayer
