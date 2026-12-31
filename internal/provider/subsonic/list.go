package subsonic

import (
	"encoding/json"
	"errors"
	"io"
)

// Subsonic hands over a playlist or the Liked songs whole, with no paging, so
// on a large library they are read a song at a time.
const (
	// listMax is how many songs of one list are shown and played.
	listMax = 50_000
	// listBytes stops a list that never ends: about a million songs.
	listBytes = 1 << 30
)

// songList collects a song list: every id, and the first max songs.
type songList struct {
	max   int
	songs []song
	ids   []flexID
}

// decode reads a reply holding a list, without holding the list's text.
func (l *songList) decode(r io.Reader) (*response, error) {
	l.songs, l.ids = nil, nil // a retry starts over
	dec := json.NewDecoder(io.LimitReader(r, listBytes))
	var out *response
	_, err := object(dec, func(key string) (json.RawMessage, error) {
		if key != "subsonic-response" {
			return nil, nil
		}
		fields, err := object(dec, func(key string) (json.RawMessage, error) {
			if key != "starred2" && key != "playlist" {
				return nil, nil
			}
			rest, err := object(dec, func(key string) (json.RawMessage, error) {
				if key != "song" && key != "entry" {
					return nil, nil
				}
				return json.RawMessage("[]"), l.read(dec)
			})
			if err != nil {
				return nil, err
			}
			return json.Marshal(rest)
		})
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		return raw, json.Unmarshal(raw, &out)
	})
	return out, err
}

func (l *songList) read(dec *json.Decoder) error {
	if err := open(dec, '['); err != nil {
		return err
	}
	for dec.More() {
		var s song
		if err := dec.Decode(&s); err != nil {
			return err
		}
		l.ids = append(l.ids, s.ID)
		if len(l.songs) < l.max {
			l.songs = append(l.songs, s)
		}
	}
	_, err := dec.Token()
	return err
}

// object reads one object. A field may consume its own value and return what
// stands for it; returning nil leaves the value to be read as it is.
func object(dec *json.Decoder, field func(string) (json.RawMessage, error)) (map[string]json.RawMessage, error) {
	if err := open(dec, '{'); err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := token.(string)
		value, err := field(key)
		if err == nil && value == nil {
			err = dec.Decode(&value)
		}
		if err != nil {
			return nil, err
		}
		out[key] = value
	}
	_, err := dec.Token()
	return out, err
}

func open(dec *json.Decoder, want json.Delim) error {
	token, err := dec.Token()
	if err == nil && token != want {
		err = errors.New("unexpected reply")
	}
	return err
}
