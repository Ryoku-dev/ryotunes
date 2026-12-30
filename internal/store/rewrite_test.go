package store

import "testing"

func TestReplaceTextRewritesSettingsAndTheCache(t *testing.T) {
	s := testStore(t)
	if err := s.setRaw("cover", "http://127.0.0.1:1/k/c"); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceText("http://127.0.0.1:1/k/", "http://127.0.0.1:2/k/"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Setting("cover"); got != "http://127.0.0.1:2/k/c" {
		t.Fatalf("cover = %q", got)
	}
}
