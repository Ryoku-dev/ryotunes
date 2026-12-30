package player

import (
	"slices"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestAnUntrustedStreamOpensAudioOnly(t *testing.T) {
	args := loadCommand(model.Stream{URL: "http://127.0.0.1/s", AudioOnly: true}, "replace")
	options := args[len(args)-1]
	if !strings.HasPrefix(options, "demuxer=lavf,demuxer-lavf-o=%") || strings.Contains(options, "hls") {
		t.Fatalf("options = %q", options)
	}
	if args := loadCommand(model.Stream{URL: "u"}, "replace"); !slices.Equal(args, []string{"loadfile", "u", "replace", "-1"}) {
		t.Fatalf("another stream got %q", args)
	}
}
