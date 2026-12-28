// Package i18n reads Ryoku's shared translation catalog, the one the desktop
// ships in /usr/share/ryoku/i18n. The English string is the key; anything
// missing comes back as written. Wrap text where it is shown with T or Tf; the
// desktop's sync.py collects the keys from those calls.
package i18n

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

var (
	once  sync.Once
	table = map[string]string{}
)

// T translates one English source string.
func T(s string) string {
	once.Do(load)
	if v := table[s]; v != "" {
		return v
	}
	// the catalog's keys are stripped: look up the words and keep the padding
	if words := strings.TrimSpace(s); words != s {
		if v := table[words]; v != "" {
			return strings.Replace(s, words, v, 1)
		}
	}
	// "Finish\u0004surface" names a sense; English shows the word
	word, _, _ := strings.Cut(s, "\x04")
	return word
}

// Tf translates a format string, then fills it.
func Tf(format string, a ...any) string { return fmt.Sprintf(T(format), a...) }

// Table is the whole catalog of the language in force, for a QML host to hand
// to Lithic.translator. Empty in English.
func Table() map[string]string {
	once.Do(load)
	return table
}

func home(env, fallback string) string {
	if v := os.Getenv(env); v != "" {
		return v
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, fallback)
}

func dirs() []string {
	return []string{os.Getenv("RYOKU_I18N_DIR"), filepath.Join(home("XDG_DATA_HOME", ".local/share"), "ryoku/i18n"), "/usr/share/ryoku/i18n"}
}

func read(path string, into any) bool {
	b, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(b, into) == nil
}

// code picks the language the desktop is set to: RYOKU_LANG, then the shell's
// setting, then the locale. The setting may hold a code or a language name.
func code(dir string) string {
	var table struct {
		Languages []struct {
			Code, Name, Native string
			Also               []string // other spellings that mean this row, such as pt for pt_BR
		} `json:"languages"`
	}
	read(filepath.Join(dir, "langs.json"), &table)
	var shell struct {
		Language string `json:"language"`
	}
	read(filepath.Join(home("XDG_CONFIG_HOME", ".config"), "ryoku/shell.json"), &shell)
	for _, v := range []string{os.Getenv("RYOKU_LANG"), shell.Language, os.Getenv("LC_ALL"), os.Getenv("LC_MESSAGES"), os.Getenv("LANG")} {
		v, _, _ = strings.Cut(strings.ReplaceAll(v, "-", "_"), ".")
		base, _, _ := strings.Cut(v, "_")
		if v == "" || strings.EqualFold(v, "auto") || v == "C" || v == "POSIX" {
			continue
		}
		for _, want := range []string{v, base} {
			for _, l := range table.Languages {
				if strings.EqualFold(l.Code, want) || strings.EqualFold(l.Name, want) || l.Native == want ||
					slices.ContainsFunc(l.Also, func(also string) bool { return strings.EqualFold(also, want) }) {
					return l.Code
				}
			}
		}
	}
	return "en"
}

func load() {
	for _, dir := range dirs() {
		if dir == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "langs.json")); err != nil {
			continue
		}
		lang := code(dir)
		if lang == "en" {
			return
		}
		read(filepath.Join(dir, lang+".json"), &table)
		// a hand fix or a locally made language beats the shipped file
		read(filepath.Join(home("XDG_CONFIG_HOME", ".config"), "ryoku/i18n", lang+".json"), &table)
		// this app's own sense of a word wins over the shared one
		for word, sense := range senses {
			if v := table[sense]; v != "" {
				table[word] = v
			}
		}
		return
	}
}
