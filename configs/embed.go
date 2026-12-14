package configs

import _ "embed"

// DefaultThemeTOML holds the embedded default theme.toml content.
//
//go:embed theme.default.toml
var DefaultThemeTOML []byte
