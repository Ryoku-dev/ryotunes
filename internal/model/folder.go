package model

import (
	"slices"
	"strings"
)

// FolderKind is the BrowseItem kind of a library folder.
const FolderKind = "folder"

// FolderRef names one library folder around a playlist.
type FolderRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// IsFolder reports whether the item is a library folder rather than a collection.
func (item BrowseItem) IsFolder() bool { return strings.EqualFold(item.Kind, FolderKind) }

// ParentFolder is the id of the folder the item sits in, "" at the top level.
func (item BrowseItem) ParentFolder() string {
	if len(item.Folders) == 0 {
		return ""
	}
	return item.Folders[len(item.Folders)-1].ID
}

// InFolder reports whether the item sits in the folder id, at any depth.
func (item BrowseItem) InFolder(id string) bool {
	return slices.ContainsFunc(item.Folders, func(folder FolderRef) bool { return folder.ID == id })
}

// FolderTree turns a library list into tree order: every folder stands as its
// own item before what it holds, and each item's Folders are those around it.
// The list carries a folder only as the path of its playlists, or as an item of
// its own when it holds nothing; items must be in the library's order.
func FolderTree(items []BrowseItem) []BrowseItem {
	out := make([]BrowseItem, 0, len(items))
	seen := make(map[string]bool)
	for _, item := range items {
		for depth, folder := range item.Folders {
			if !seen[folder.ID] {
				seen[folder.ID] = true
				out = append(out, BrowseItem{Kind: FolderKind, ID: folder.ID, Title: folder.Title, Folders: item.Folders[:depth:depth]})
			}
		}
		if item.IsFolder() {
			if !seen[item.ID] {
				seen[item.ID] = true
				out = append(out, item)
			}
			continue
		}
		out = append(out, item)
	}
	return out
}
