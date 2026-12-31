package state

import (
	"encoding/json"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// Pages reload on the library revision, so a change of account must move it.
func TestASubsonicSignInReloadsThePages(t *testing.T) {
	store := NewEmpty()
	before := store.Snapshot().LibraryRevision
	if err := store.Apply(protocol.EventSubsonicAuth, json.RawMessage(`{"state":"signed_in","server":"https://two.example.com"}`)); err != nil {
		t.Fatal(err)
	}
	if after := store.Snapshot(); after.LibraryRevision == before || after.ChangedLibraryID != "" {
		t.Fatalf("revision %d, changed %q", after.LibraryRevision, after.ChangedLibraryID)
	}
}
