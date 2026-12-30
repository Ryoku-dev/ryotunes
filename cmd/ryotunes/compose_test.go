package main

import (
	"os"
	"testing"
)

// a bare "en_IN" has no compose table and Gio quit on it, so neither Ryostore
// nor Ryotunes opened (Ryoku-dev/ryoku#1306)
func TestComposeLocale(t *testing.T) {
	for _, c := range []struct{ all, ctype, lang, key, want string }{
		{lang: "en_IN", key: "LC_CTYPE", want: "en_IN.UTF-8"},
		{all: "en_IN", lang: "en_US.UTF-8", key: "LC_ALL", want: "en_IN.UTF-8"},
		{ctype: "xx_XX", key: "LC_CTYPE", want: "en_US.UTF-8"},
		{lang: "en_US.UTF-8", key: "LC_CTYPE", want: ""},
	} {
		t.Setenv("LC_ALL", c.all)
		t.Setenv("LC_CTYPE", c.ctype)
		t.Setenv("LANG", c.lang)
		composeLocale()
		if got := os.Getenv(c.key); got != c.want {
			t.Errorf("LC_ALL=%q LC_CTYPE=%q LANG=%q: %s = %q, want %q", c.all, c.ctype, c.lang, c.key, got, c.want)
		}
	}
}
