package art

import "testing"

func TestHighResolutionSource(t *testing.T) {
	tests := []struct {
		name   string
		url    string
		size   int
		want   string
		sameOK bool
	}{
		{
			name: "yt3 big", size: 768,
			url:  "https://yt3.googleusercontent.com/abc123=s120-c-k-c0x00ffffff-no-rj",
			want: "https://yt3.googleusercontent.com/abc123=w768-h768",
		},
		{
			name: "yt3 small stays", size: 192,
			url:  "https://yt3.googleusercontent.com/abc123=w120-h120-l90-rj",
			want: "https://yt3.googleusercontent.com/abc123=w120-h120-l90-rj",
		},
		{
			name: "scdn 320", size: 384,
			url:  "https://i.scdn.co/image/ab67616d00001e02aabbccddeeff001122334455",
			want: "https://i.scdn.co/image/ab67616d00004241aabbccddeeff001122334455",
		},
		{
			name: "scdn 640", size: 768,
			url:  "https://i.scdn.co/image/ab67616d00002a2faabbccddeeff001122334455",
			want: "https://i.scdn.co/image/ab67616d000064f4aabbccddeeff001122334455",
		},
		{
			name: "local file", size: 768,
			url:  "file:///home/user/cover.png",
			want: "file:///home/user/cover.png",
		},
		{
			name: "unknown host", size: 768,
			url:  "https://example.com/cover.jpg",
			want: "https://example.com/cover.jpg",
		},
		{
			name: "scdn short", size: 768,
			url:  "https://i.scdn.co/image/ab67616d0000",
			want: "https://i.scdn.co/image/ab67616d0000",
		},
	}
	for _, test := range tests {
		if got := highResolutionSource(test.url, test.size); got != test.want {
			t.Errorf("%s: got %q want %q", test.name, got, test.want)
		}
	}
}
