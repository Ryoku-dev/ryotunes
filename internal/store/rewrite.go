package store

import "fmt"

// ReplaceText replaces from with to wherever settings and saved songs hold it.
func (s *Store) ReplaceText(from, to string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("rewrite saved text: %w", err)
	}
	defer tx.Rollback()
	for _, query := range []string{
		"UPDATE settings SET value = replace(value, ?1, ?2) WHERE instr(value, ?1) > 0",
		"UPDATE plays SET song_json = replace(song_json, ?1, ?2) WHERE instr(song_json, ?1) > 0",
		"UPDATE local_playlist_tracks SET song_json = replace(song_json, ?1, ?2) WHERE instr(song_json, ?1) > 0",
	} {
		if _, err := tx.Exec(query, from, to); err != nil {
			return fmt.Errorf("rewrite saved text: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("rewrite saved text: %w", err)
	}
	return s.loadSettings()
}
