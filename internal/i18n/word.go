package i18n

// Word translates an English word the program also compares, stores or sends,
// or one held in a package-level table. Call it only where the word is drawn;
// anything else comes back as given.
func Word(s string) string {
	switch s {
	case "Home":
		return T("Home")
	case "Library":
		return T("Library")
	case "Radio":
		return T("Radio")
	case "Downloads":
		return T("Downloads")
	case "Playlists":
		return T("Playlists")
	case "Settings":
		return T("Settings")
	case "Search":
		return T("Search")
	case "Now playing":
		return T("Now playing")
	case "Equalizer":
		return T("Equalizer")
	case "Diagnostics":
		return T("Diagnostics")
	case "Recap":
		return T("Recap")
	case "Collection":
		return T("Collection")
	case "Album":
		return T("Album")
	case "Artist":
		return T("Artist")
	case "Browse":
		return T("Browse")
	case "Playlist":
		return T("Playlist")
	case "Local":
		return T("Local")
	case "Songs":
		return T("Songs")
	case "Song":
		return T("Song")
	case "Albums":
		return T("Albums")
	case "Artists":
		return T("Artists")
	case "Liked songs":
		return T("Liked songs")
	case "Earlier":
		return T("Earlier")
	case "Up next":
		return T("Up next")
	case "Next":
		return T("Next")
	case "Recommended":
		return T("Recommended")
	case "Popular":
		return T("Popular")
	case "Favourites":
		return T("Favourites")
	case "Recent":
		return T("Recent")
	case "By country":
		return T("By country")
	case "By genre":
		return T("By genre")
	case "All":
		return T("All")
	case "Active":
		return T("Active")
	case "Saved":
		return T("Saved")
	case "Failed":
		return T("Failed")
	case "Warnings":
		return T("Warnings")
	case "Errors":
		return T("Errors")
	case "Daemon":
		return T("Daemon")
	case "Client":
		return T("Client")
	case "Lyrics":
		return T("Lyrics")
	case "Queue":
		return T("Queue")
	case "Together":
		return T("Together")
	case "Flat":
		return T("Flat")
	case "Slowed and reverb":
		return T("Slowed and reverb")
	case "Nightcore":
		return T("Nightcore")
	case "Bass boost":
		return T("Bass boost")
	case "Wide":
		return T("Wide")
	case "Default":
		return T("Default")
	case "Newest first":
		return T("Newest first")
	case "Oldest first":
		return T("Oldest first")
	case "Title":
		return T("Title")
	case "Bell":
		return T("Bell")
	case "Low shelf":
		return T("Low shelf")
	case "High shelf":
		return T("High shelf")
	case "Low pass":
		return T("Low pass")
	case "High pass":
		return T("High pass")
	case "Notch":
		return T("Notch")
	case "Band pass":
		return T("Band pass")
	case "Comfortable":
		return T("Comfortable")
	case "Compact":
		return T("Compact")
	case "Bars":
		return T("Bars")
	case "Curve":
		return T("Curve")
	case "Oscilloscope":
		return T("Oscilloscope")
	case "Vectorscope":
		return T("Vectorscope")
	case "Album art":
		return T("Album art")
	case "Source":
		return T("Source")
	case "Desktop":
		return T("Desktop")
	case "Low":
		return T("Low")
	case "Auto":
		return T("Auto")
	case "High":
		return T("High")
	case "Medium":
		return T("Medium")
	case "Standard":
		return T("Standard")
	case "Off":
		return T("Off")
	case "Original":
		return T("Original")
	case "Picture":
		return T("Picture")
	case "Video":
		return T("Video")
	case "Story":
		return T("Story")
	case "Post":
		return T("Post")
	case "Square":
		return T("Square")
	case "Holo card":
		return T("Holo card")
	case "Cover colours":
		return T("Cover colours")
	case "Cover":
		return T("Cover")
	case "Dark":
		return T("Dark")
	case "Design":
		return T("Design")
	case "Colours":
		return T("Colours")
	case "Light or dark":
		return T("Light or dark")
	case "Contrast":
		return T("Contrast")
	case "Tint":
		return T("Tint")
	case "Reduce motion":
		return T("Reduce motion")
	case "The shape of every Ryoku app: Lithic, Material, Adwaita or Fluent":
		return T("The shape of every Ryoku app: Lithic, Material, Adwaita or Fluent")
	case "Ryoku's own colours, or the desktop's from your wallpaper":
		return T("Ryoku's own colours, or the desktop's from your wallpaper")
	case "For the whole desktop":
		return T("For the whole desktop")
	case "High makes text and the lines between things stronger":
		return T("High makes text and the lines between things stronger")
	case "How much of the wallpaper's hue the surfaces take":
		return T("How much of the wallpaper's hue the surfaces take")
	case "Stills Ryotunes' animations with the rest of the desktop":
		return T("Stills Ryotunes' animations with the rest of the desktop")
	case "Playlist actions":
		return T("Playlist actions")
	case "Export to file":
		return T("Export to file")
	case "Edit playlist":
		return T("Edit playlist")
	case "Website":
		return T("Website")
	case "Issues":
		return T("Issues")
	case "Your week":
		return T("Your week")
	case "How Ryotunes signs in, plays, keeps your music and wears the desktop's look.":
		return T("How Ryotunes signs in, plays, keeps your music and wears the desktop's look.")
	case "Your playlists did not load. Ryotunes tries again when the library changes.":
		return T("Your playlists did not load. Ryotunes tries again when the library changes.")
	case "Shape everything Ryotunes plays. Drag a node or a fader, and double-click the curve to add a band.":
		return T("Shape everything Ryotunes plays. Drag a node or a fader, and double-click the curve to add a band.")
	case "X, Instagram, Threads, Bluesky":
		return T("X, Instagram, Threads, Bluesky")
	case "Discord, Telegram, WhatsApp":
		return T("Discord, Telegram, WhatsApp")
	case "X, Mastodon, YouTube posts":
		return T("X, Mastodon, YouTube posts")
	case "Reels, TikTok, Shorts, Stories":
		return T("Reels, TikTok, Shorts, Stories")
	case "Account":
		return T("Account")
	case "Playback":
		return T("Playback")
	case "Sound":
		return T("Sound")
	case "Local music":
		return T("Local music")
	case "Appearance":
		return T("Appearance")
	case "Integrations":
		return T("Integrations")
	case "Data and storage":
		return T("Data and storage")
	case "About":
		return T("About")
	case "GIF":
		return T("GIF")
	case "Big words":
		return T("Big words")
	case "Typed":
		return T("Typed")
	case "Sticker":
		return T("Sticker")
	case "Common card":
		return T("Common card")
	case "Rare card":
		return T("Rare card")
	case "Epic card":
		return T("Epic card")
	case "Legendary card":
		return T("Legendary card")
	case "Mythic card":
		return T("Mythic card")
	case "Spatial":
		return T("Spatial")
	case "Mid":
		return T("Mid")
	case "Studio":
		return T("Studio")
	case "Front row":
		return T("Front row")
	case "Left stage":
		return T("Left stage")
	case "Right stage":
		return T("Right stage")
	case "Far left":
		return T("Far left")
	case "Far right":
		return T("Far right")
	case "Back of hall":
		return T("Back of hall")
	case "Behind you":
		return T("Behind you")
	case "Rear left":
		return T("Rear left")
	case "Rear right":
		return T("Rear right")
	case "Bass behind":
		return T("Bass behind")
	case "Custom":
		return T("Custom")
	case "Place the music around you: left or right, in front or behind. Drag the source or use the arrow keys; depth lowers the level, rolls off the air and adds early reflections. Split bands to place low, mid and high frequencies apart.":
		return T("Place the music around you: left or right, in front or behind. Drag the source or use the arrow keys; depth lowers the level, rolls off the air and adds early reflections. Split bands to place low, mid and high frequencies apart.")
	}
	return s
}

// Words is Word for a row of labels.
func Words(values []string) []string {
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = Word(value)
	}
	return out
}

// Name translates the collection names Ryotunes makes up itself and sends on
// as a queue's source; any other name is shown as received.
func Name(s string) string {
	// ponytail: a user's playlist with exactly one of these names shows translated.
	switch s {
	case "Liked songs":
		return T("Liked songs")
	case "Downloads":
		return T("Downloads")
	case "Local files":
		return T("Local files")
	case "Your week":
		return T("Your week")
	case "Playlist":
		return T("Playlist")
	case "Album":
		return T("Album")
	case "Artist":
		return T("Artist")
	}
	return s
}
