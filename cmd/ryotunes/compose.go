package main

/*
#cgo pkg-config: xkbcommon
#include <stdlib.h>
#include <xkbcommon/xkbcommon-compose.h>

static int has_compose(const char *locale) {
	struct xkb_context *ctx = xkb_context_new(XKB_CONTEXT_NO_FLAGS);
	struct xkb_compose_table *table = ctx ? xkb_compose_table_new_from_locale(ctx, locale, XKB_COMPOSE_COMPILE_NO_FLAGS) : NULL;
	int found = table != NULL;
	xkb_compose_table_unref(table);
	xkb_context_unref(ctx);
	return found;
}
*/
import "C"

import (
	"os"
	"unsafe"
)

func hasCompose(locale string) bool {
	name := C.CString(locale)
	defer C.free(unsafe.Pointer(name))
	return C.has_compose(name) != 0
}

// composeLocale hands Gio a locale libxkbcommon has a compose table for. Gio
// quits without one, and a bare name such as "en_IN" has none
func composeLocale() {
	key, locale := "LC_ALL", os.Getenv("LC_ALL")
	if locale == "" {
		key, locale = "LC_CTYPE", os.Getenv("LC_CTYPE")
	}
	if locale == "" {
		locale = os.Getenv("LANG")
	}
	if locale == "" || hasCompose(locale) {
		return
	}
	next := locale + ".UTF-8"
	if !hasCompose(next) {
		next = "en_US.UTF-8"
	}
	os.Setenv(key, next)
}
