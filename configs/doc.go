// Package configs embute os arquivos de configuracao padrao do workspace
// (como o tema default em theme.default.toml) dentro do binario via go:embed.
//
// O embed garante que a TUI funcione em qualquer maquina sem depender de
// arquivos externos, mantendo o binario unico e portavel.
package configs
