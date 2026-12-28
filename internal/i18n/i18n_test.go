package i18n

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestTheDesktopsLanguageIsUsed(t *testing.T) {
	dir, config := t.TempDir(), t.TempDir()
	put := func(path, text string) {
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(dir, "langs.json"), `{"languages":[{"code":"en","name":"English"},{"code":"pt_BR","name":"Portuguese (Brazil)","native":"Português"},{"code":"es","name":"Spanish","native":"Español"}]}`)
	put(filepath.Join(dir, "es.json"), `{"Open":"Abrir","%d files":"%d archivos"}`)
	put(filepath.Join(config, "ryoku/shell.json"), `{"language":"Español"}`)
	t.Setenv("RYOKU_I18N_DIR", dir)
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("RYOKU_LANG", "")
	once, table = sync.Once{}, map[string]string{}

	for got, want := range map[string]string{T("Open"): "Abrir", Tf("%d files", 2): "2 archivos", T("Missing"): "Missing", T(" Open\n"): " Abrir\n", T(" Missing "): " Missing ", T("Finish\u0004surface"): "Finish"} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestTheAppsSenseOfAWordWins(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "langs.json"), []byte(`{"languages":[{"code":"es","name":"Spanish"}]}`), 0o644)
	os.WriteFile(filepath.Join(dir, "es.json"), []byte(`{"Play":"Reproducir","Play\u0004game":"Jugar"}`), 0o644)
	t.Setenv("RYOKU_I18N_DIR", dir)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("RYOKU_LANG", "es")
	kept := senses
	senses = map[string]string{"Play": "Play\u0004game"}
	defer func() { senses = kept }()
	once, table = sync.Once{}, map[string]string{}
	if got := T("Play"); got != "Jugar" {
		t.Errorf("T(Play) = %q, want Jugar", got)
	}
}

func TestPortugueseReadsTheBrazilianCatalog(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "langs.json"), []byte(`{"languages":[{"code":"en","name":"English"},{"code":"pt_BR","name":"Portuguese (Brazil)","also":["pt","Portuguese"]}]}`), 0o644)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for said, want := range map[string]string{"pt_PT.UTF-8": "pt_BR", "pt": "pt_BR", "portuguese": "pt_BR", "pl_PL.UTF-8": "en"} {
		t.Setenv("RYOKU_LANG", said)
		t.Setenv("LC_ALL", "C")
		t.Setenv("LC_MESSAGES", "C")
		t.Setenv("LANG", "C")
		if got := code(dir); got != want {
			t.Errorf("code(%s) = %q, want %q", said, got, want)
		}
	}
}
