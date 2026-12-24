package i18n

// Words this app means differently from the shared catalog's plain entry. The
// part after the \u0004 names the sense; it is never shown.
var senses = map[string]string{
	"Bars":     "Bars\u0004visualizer",
	"Home":     "Home\u0004page",
	"Location": "Location\u0004file",
	"Queue":    "Queue\u0004tab",
}
