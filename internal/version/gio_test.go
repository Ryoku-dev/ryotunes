package version

import (
	"fmt"
	"os"
	"regexp"
	"testing"
)

// Older Gio waits for ever while its window is hidden on another workspace, and
// Hyprland then asks to terminate the app. Gio's commit 2c50760d75 ended that.
func TestGioAnswersWhileHidden(t *testing.T) {
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`(?m)^\s*gioui\.org (v\S+)`).FindSubmatch(mod)
	if found == nil {
		t.Fatal("go.mod does not name gioui.org")
	}
	var major, minor, patch, date int
	n, _ := fmt.Sscanf(string(found[1]), "v%d.%d.%d-0.%d", &major, &minor, &patch, &date)
	if n < 3 {
		t.Fatalf("cannot read the version %s", found[1])
	}
	number := major*1_000_000 + minor*1_000 + patch
	if number < 10_004 || n == 4 && number == 10_004 && date < 20261117122235 {
		t.Errorf("Gio %s is older than the fix, 2c50760d75 of 17 November 2026", found[1])
	}
}
