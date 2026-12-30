package queue

import (
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

type oneRating model.Rating

func (r oneRating) Rating(string) *model.Rating {
	rating := model.Rating(r)
	return &rating
}

// A Subsonic row liked under one account does not stay liked under the next;
// other services keep the rating their own answer carried.
func TestTheKnownRatingWinsForSubsonicRows(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.ratings = oneRating(model.RatingIndifferent)
	liked := model.RatingLike
	for id, want := range map[string]model.Rating{"subsonic:track:k:1": model.RatingIndifferent, "abc": model.RatingLike} {
		if got := q.ratedLocked(model.Track{VideoID: id, Rating: &liked}); *got.Rating != want {
			t.Errorf("%s rated %v, want %v", id, *got.Rating, want)
		}
	}
}
