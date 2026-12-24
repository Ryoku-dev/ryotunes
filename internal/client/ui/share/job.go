package share

import (
	"bufio"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
)

// A card is made in a process of its own, on spare processor time and, when the PC
// has a second graphics chip the desktop does not use, on that one: drawing
// hundreds of full-size frames beside the window made the whole desktop
// stutter.

// JobFlag starts the process that makes one card, read from its stdin.
const JobFlag = "--make-card"

// job is one card to make, as sent to that process.
type job struct {
	Path   string
	Kind   Kind
	Look   look.CardLook
	Format look.CardFormat
	Song   look.CardSong
	Design design.Style
	Audio  *Audio
	Cover  *image.NRGBA
}

// silentLine is what the process prints for a video saved without sound.
const silentLine = "silent"

// Make draws the card from cover and writes it to path as kind, as Save
// does, in a process of its own.
func Make(ctx context.Context, path string, kind Kind, card Card, cover image.Image, progress func(float32)) error {
	work := job{Path: path, Kind: kind, Look: card.Look, Format: card.Format, Song: card.Song, Design: card.Design, Audio: card.Audio}
	work.Song.Spectrum = nil
	if cover != nil {
		work.Cover = look.CardCoverSource(cover)
	}
	env, spare := spareGPU("/sys/class/drm")
	err := runJob(ctx, work, env, progress)
	if err != nil && spare && ctx.Err() == nil && !errors.Is(err, ErrSilent) {
		// the second chip would not draw it; the first one can
		err = runJob(ctx, work, nil, progress)
	}
	if err != nil && !errors.Is(err, ErrSilent) {
		_ = os.Remove(path + ".part" + filepath.Ext(path))
	}
	return err
}

func runJob(ctx context.Context, work job, env []string, progress func(float32)) error {
	// this very program, even when an update has replaced its file
	self := "/proc/" + strconv.Itoa(os.Getpid()) + "/exe"
	args := append(gently("/sys/devices/system/cpu"), self, JobFlag)
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = append(os.Environ(), env...)
	// its own group, so stopping it stops the encoder too
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start the card maker: %w", err)
	}
	go func() {
		_ = gob.NewEncoder(stdin).Encode(work)
		_ = stdin.Close()
	}()
	silent := false
	lines := bufio.NewScanner(stdout)
	for lines.Scan() {
		if lines.Text() == silentLine {
			silent = true
		} else if p, err := strconv.ParseFloat(lines.Text(), 32); err == nil && progress != nil {
			progress(float32(p))
		}
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New(strings.TrimSpace(stderr.String() + " " + err.Error()))
	}
	if silent {
		return ErrSilent
	}
	return nil
}

// gently is the command that runs another out of the desktop's way: only on
// time nothing else wants, and on half the processor's cores, both threads
// of each, so the rest stay free. On all of them the job is no faster, and
// one desktop frame in a hundred came late at 165 Hz. cpus is
// /sys/devices/system/cpu.
func gently(cpus string) []string {
	if _, err := exec.LookPath("chrt"); err != nil {
		return []string{"nice", "-n", "19"}
	}
	run := []string{"chrt", "--idle", "0"}
	files, _ := filepath.Glob(filepath.Join(cpus, "cpu[0-9]*", "topology", "thread_siblings_list"))
	var cores []string
	for _, file := range files {
		if value, err := os.ReadFile(file); err == nil {
			if core := strings.TrimSpace(string(value)); core != "" && !slices.Contains(cores, core) {
				cores = append(cores, core)
			}
		}
	}
	if _, err := exec.LookPath("taskset"); err != nil || len(cores) < 4 {
		return run
	}
	return append(run, "taskset", "--cpu-list", strings.Join(cores[:len(cores)/2], ","))
}

// RunJob makes the one card read from in, telling out how far along it is.
func RunJob(in io.Reader, out io.Writer) error {
	var work job
	if err := gob.NewDecoder(in).Decode(&work); err != nil {
		return fmt.Errorf("read the card: %w", err)
	}
	var cover image.Image
	if work.Cover != nil {
		cover = work.Cover
	}
	card := Card{Look: work.Look, Format: work.Format, Song: work.Song, Art: look.NewCardArt(cover), Design: work.Design, Audio: work.Audio}
	err := Save(context.Background(), work.Path, work.Kind, card, func(p float32) { fmt.Fprintln(out, p) })
	if errors.Is(err, ErrSilent) {
		fmt.Fprintln(out, silentLine)
		return nil
	}
	return err
}

// mesaVendor is the EGL vendor file that picks Mesa where NVIDIA's own
// driver is installed beside it.
const mesaVendor = "/usr/share/glvnd/egl_vendor.d/50_mesa.json"

// spareGPU is the environment that draws on a graphics chip no screen hangs
// from, when another one drives the screens; drm is /sys/class/drm.
func spareGPU(drm string) (env []string, ok bool) {
	cards, _ := filepath.Glob(filepath.Join(drm, "card[0-9]*"))
	screens, spare := false, ""
	for _, card := range cards {
		if strings.Contains(filepath.Base(card), "-") {
			continue
		}
		lit := false
		statuses, _ := filepath.Glob(card + "-*/status")
		for _, status := range statuses {
			if value, err := os.ReadFile(status); err == nil && strings.TrimSpace(string(value)) == "connected" {
				lit = true
			}
		}
		if lit {
			screens = true
			continue
		}
		driver, _ := os.Readlink(filepath.Join(card, "device", "driver"))
		device, _ := filepath.EvalSymlinks(filepath.Join(card, "device"))
		switch filepath.Base(driver) {
		case "amdgpu", "radeon", "i915", "xe":
			spare = "pci-" + strings.NewReplacer(":", "_", ".", "_").Replace(filepath.Base(device))
		}
	}
	if !screens || spare == "" {
		return nil, false
	}
	env = []string{"EGL_PLATFORM=surfaceless", "DRI_PRIME=" + spare}
	if _, err := os.Stat(mesaVendor); err == nil {
		env = append(env, "__EGL_VENDOR_LIBRARY_FILENAMES="+mesaVendor)
	}
	return env, true
}
