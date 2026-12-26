// Package extension embeds the theme code shared by the popup and desktop.
package extension

import _ "embed"

//go:embed ghostty.mjs
var GhosttyModule string
