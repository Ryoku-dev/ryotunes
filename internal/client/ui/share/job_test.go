package share

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
)

// TestMain lets this test binary stand in for Ryotunes when Make starts
// the process that makes a card.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == JobFlag {
		if err := RunJob(os.Stdin, os.Stdout); err != nil {
			os.Stderr.WriteString(err.Error())
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// A card made in its own process is the card Save makes, and stopping it
// leaves neither a file nor a process behind.
func TestMakeDrawsInAProcessOfItsOwn(t *testing.T) {
	cover := testCover(t)
	card := Card{Look: look.CardLook{Style: look.CardHolo, Rarity: look.RarityEpic}, Format: look.CardSquare, Song: testSong, Design: testDesign}
	dir := t.TempDir()
	path := filepath.Join(dir, "card.png")
	if err := Make(context.Background(), path, Picture, card, cover, nil); err != nil {
		if strings.Contains(err.Error(), "renderer") {
			t.Skipf("no GPU for headless rendering: %v", err)
		}
		t.Fatal(err)
	}
	made, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(made, []byte("\x89PNG")) {
		t.Fatalf("no picture was made: %v", err)
	}
	if testing.Short() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	video := filepath.Join(dir, "card.mp4")
	if err := Make(ctx, video, Video, card, cover, func(p float32) {
		if p > .1 {
			cancel()
		}
	}); err != context.Canceled {
		t.Fatalf("a stopped card returned %v", err)
	}
	left, _ := os.ReadDir(dir)
	if len(left) != 1 {
		t.Fatalf("a stopped card left %v", left)
	}
}

// Cards are drawn on the chip no screen hangs from, and only when there is
// one that Mesa drives.
func TestSpareGPUIsTheOneWithNoScreen(t *testing.T) {
	type gpu struct{ driver, status string }
	build := func(gpus ...gpu) string {
		root := t.TempDir()
		drm := filepath.Join(root, "drm")
		for i, g := range gpus {
			name := "card" + string(rune('0'+i))
			device := filepath.Join(root, "pci0000:00", "0000:0"+string(rune('1'+i))+":00.0")
			driver := filepath.Join(root, "drivers", g.driver)
			for _, dir := range []string{device, driver, filepath.Join(drm, name), filepath.Join(drm, name+"-eDP-1")} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			_ = os.Symlink(driver, filepath.Join(device, "driver"))
			_ = os.Symlink(device, filepath.Join(drm, name, "device"))
			_ = os.WriteFile(filepath.Join(drm, name+"-eDP-1", "status"), []byte(g.status+"\n"), 0o644)
		}
		return drm
	}
	env, ok := spareGPU(build(gpu{"amdgpu", "disconnected"}, gpu{"nvidia", "connected"}))
	if !ok || !slices.Contains(env, "DRI_PRIME=pci-0000_01_00_0") {
		t.Fatalf("the idle AMD chip was not picked: %v %v", env, ok)
	}
	for name, drm := range map[string]string{
		"one chip":               build(gpu{"i915", "connected"}),
		"an idle NVIDIA":         build(gpu{"i915", "connected"}, gpu{"nvidia", "disconnected"}),
		"no screen at all":       build(gpu{"amdgpu", "disconnected"}),
		"both chips with screen": build(gpu{"i915", "connected"}, gpu{"amdgpu", "connected"}),
	} {
		if env, ok := spareGPU(drm); ok {
			t.Fatalf("%s: picked %v", name, env)
		}
	}
}

// A long video takes fewer bits a second, so it still fits the upload.
func TestLongVideosTakeFewerBits(t *testing.T) {
	for _, seconds := range []float64{10, 15, 30} {
		rate := rateFor(seconds)
		if total := float64(rate+soundRate) * seconds / 8; total > uploadLimit {
			t.Fatalf("%.0f s takes %.1f MB", seconds, total/(1<<20))
		}
	}
	if rateFor(10) != videoRate {
		t.Fatalf("a short video is held to %d bits a second", rateFor(10))
	}
}

// The job keeps to half the cores, whole ones, and to all of a small processor.
func TestJobLeavesHalfTheCoresFree(t *testing.T) {
	if _, err := exec.LookPath("taskset"); err != nil {
		t.Skip("no taskset")
	}
	for cores, want := range map[int]string{8: "chrt --idle 0 taskset --cpu-list 0,8,1,9,2,10,3,11", 2: "chrt --idle 0"} {
		dir := t.TempDir()
		for cpu := range cores * 2 {
			topology := filepath.Join(dir, "cpu"+strconv.Itoa(cpu), "topology")
			if err := os.MkdirAll(topology, 0o755); err != nil {
				t.Fatal(err)
			}
			core := cpu % cores
			if err := os.WriteFile(filepath.Join(topology, "thread_siblings_list"), []byte(fmt.Sprintf("%d,%d\n", core, core+cores)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if got := strings.Join(gently(dir), " "); got != want {
			t.Errorf("%d cores: %q, want %q", cores, got, want)
		}
	}
}
