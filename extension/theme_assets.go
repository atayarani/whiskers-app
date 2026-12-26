// Package extension embeds the theme code shared by the popup and desktop.
package extension

import "embed"

//go:embed ghostty.mjs palette.mjs
var ThemeAssets embed.FS
