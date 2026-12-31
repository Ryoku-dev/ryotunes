package art

import (
	"strconv"
	"strings"
)

// The daemon's thumbnail links are small: YouTube ships 120 px and Spotify's
// link carries a fixed size code. A 520 dp now playing cover drawn from a
// 120 px source is a blur that reads as still loading, so large requests
// fetch the provider's own bigger variant. Below highResolutionFrom the
// small source stays: tiles and rows never show the difference and the
// bytes stay cheap.

const highResolutionFrom = 256

// subsonicCoverMax is the largest cover asked of a Subsonic server.
const subsonicCoverMax = 600

// highResolutionSource returns the URL to fetch for a cover displayed at
// size pixels. It only rewrites http(s) provider links it knows; anything
// else (local files, collages' own links, unknown hosts) passes through.
func highResolutionSource(rawURL string, size int) string {
	// A Subsonic server resizes to order, so ask for what is drawn.
	if strings.HasPrefix(rawURL, "http://127.0.0.1:") && strings.Contains(rawURL, "/subsonic-cover/") {
		return rawURL + "?size=" + strconv.Itoa(min(size, subsonicCoverMax))
	}
	if size < highResolutionFrom || strings.HasPrefix(rawURL, "file://") || strings.HasPrefix(rawURL, "/") {
		return rawURL
	}
	at := strings.Index(rawURL, "://")
	if at < 0 {
		return rawURL
	}
	host := rawURL[at+3:]
	if slash := strings.Index(host, "/"); slash >= 0 {
		host = host[:slash]
	}
	switch host {
	case "yt3.googleusercontent.com":
		// https://yt3.googleusercontent.com/<token>=<suffix>: the suffix sets
		// the size, so w{size}-h{size} asks Google for the real pixels.
		if eq := strings.LastIndex(rawURL, "="); eq >= 0 && !strings.Contains(rawURL[eq+1:], "/") {
			return rawURL[:eq+1] + "w" + strconv.Itoa(size) + "-h" + strconv.Itoa(size)
		}
	case "i.scdn.co":
		// https://i.scdn.co/image/ab67616d0000{code}{hash}; the code names
		// the width: 1e02 64, 2a2f 128, 4241 320, 64f4 640.
		const marker = "ab67616d0000"
		cut := strings.Index(rawURL, marker)
		if cut < 0 || len(rawURL) < cut+len(marker)+4 {
			return rawURL
		}
		code := "4241"
		if size >= 512 {
			code = "64f4"
		}
		return rawURL[:cut+len(marker)] + code + rawURL[cut+len(marker)+4:]
	}
	return rawURL
}
