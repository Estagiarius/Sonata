package configs

import _ "embed"

// DefaultThemeTOML contem o conteudo embutido do tema padrao (theme.default.toml),
// usado como fallback quando nao ha tema customizado do usuario.
//
//go:embed theme.default.toml
var DefaultThemeTOML []byte
