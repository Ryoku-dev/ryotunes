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

	for got, want := range map[string]string{T("Open"): "Abrir", Tf("%d files", 2): "2 archivos", T("Missing"): "Missing", T(" Open\n"): " Abrir\n", T(" Missing "): " Missing "} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
