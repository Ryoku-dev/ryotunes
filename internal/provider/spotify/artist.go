package spotify

import (
	"context"

	"github.com/devgianlu/go-librespot/spclient"
)

// SetArtistSubscribed implements provider.ArtistSubscriber by following or
// unfollowing the artist in the account's own artist collection set.
func (p *Spotify) SetArtistSubscribed(ctx context.Context, channelID string, subscribed bool) error {
	defer p.forgetLibrary(false)
	bare, err := bareID(channelID, "artist")
	if err != nil {
		return err
	}
	sess, err := p.session(ctx)
	if err != nil {
		return err
	}
	return mapProviderError(sess.Spclient().CollectionWrite(ctx, sess.Username(), artistSet, []string{"spotify:artist:" + bare}, !subscribed))
}

// artistSubscribed asks the collection service whether the account follows the
// artist, so the page shows the truth without waiting for a full library read.
func artistSubscribed(ctx context.Context, sp *spclient.Spclient, username, uri string) bool {
	found, err := sp.CollectionContains(ctx, username, artistSet, []string{uri})
	return err == nil && len(found) > 0 && found[0]
}
