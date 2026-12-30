package model

import (
	"slices"
	"testing"
)

func TestFolderTree(t *testing.T) {
	a, b := FolderRef{ID: "a", Title: "A"}, FolderRef{ID: "b", Title: "B"}
	tree := FolderTree([]BrowseItem{
		{Kind: "playlist", ID: "top"},
		{Kind: "playlist", ID: "inner", Folders: []FolderRef{a, b}},
		{Kind: "playlist", ID: "outer", Folders: []FolderRef{a}},
		{Kind: FolderKind, ID: "empty", Folders: []FolderRef{a}},
	})
	var got []string
	for _, item := range tree {
		got = append(got, item.ParentFolder()+">"+item.ID)
	}
	if want := []string{">top", ">a", "a>b", "b>inner", "a>outer", "a>empty"}; !slices.Equal(got, want) {
		t.Fatalf("tree = %q, want %q", got, want)
	}
	if !tree[3].InFolder("a") || !tree[3].InFolder("b") || tree[0].InFolder("a") {
		t.Fatal("InFolder")
	}
}
