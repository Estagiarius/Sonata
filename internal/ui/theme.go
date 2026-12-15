package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"tui-workspace/configs"
)

// ThemeMeta guarda os metadados e flags de comportamento do topo do theme.toml:
// nome do tema, se deve degradar para 16 cores ANSI (Fallback16Colors, RNF-01 e
// RNF-06) e a largura máxima da coluna de leitura usada no Modo Zen (MaxReadingWidth,
// Seção 4.1 da especificação).
type ThemeMeta struct {
	// Name identifica o nome legível do tema configurado (padrão: "Calm Focus").
	Name string `toml:"name"`
	// Fallback16Colors habilita a troca automática para a paleta ANSI de 16 cores em
	// terminais sem suporte TrueColor, como TERM=linux (RNF-01, RNF-06).
	Fallback16Colors bool `toml:"fallback_16_colors"`
	// MaxReadingWidth define o limite editorial de colunas no Modo Zen (padrão: 78, Seção 4.1).
	MaxReadingWidth int `toml:"max_reading_width"`
}

// Palette define todos os tokens de cor semânticos do Design System (Seção 4.2):
// superfícies, bordas, tipografia, contextos de domínio (ctx_psi, ctx_doc, ctx_dev,
// ctx_tdah, ctx_files) e estados do sistema (state_ok, state_warn, state_err, state_ai).
// Os módulos e componentes usam apenas estes tokens — nunca códigos Hex literais —
// garantindo troca de tema transparente e degradação automática entre TrueColor e ANSI16 (RNF-01).
type Palette struct {
	// BgBase é o fundo principal da tela (token bg_base), suavizado para conforto ocular (Seção 4.1).
	BgBase string `toml:"bg_base"`
	// BgSurface é o fundo elevado de modais, barras de cabeçalho e linha selecionada (token bg_surface).
	BgSurface string `toml:"bg_surface"`
	// BorderMuted colore bordas de painéis inativos e separadores discretos (token border_muted).
	BorderMuted string `toml:"border_muted"`
	// BorderFocus destaca a borda do painel ou componente com foco ativo (token border_focus).
	BorderFocus string `toml:"border_focus"`
	// TextPrimary colore títulos e corpo principal de leitura sem contraste agressivo (token text_primary).
	TextPrimary string `toml:"text_primary"`
	// TextSecondary colore subtítulos, datas, rótulos e dicas de atalho (token text_secondary).
	TextSecondary string `toml:"text_secondary"`
	// TextMuted colore placeholders, itens concluídos e indicadores secundários (token text_muted).
	TextMuted string `toml:"text_muted"`
	// CtxPsi identifica o contexto de Saúde e Psicologia, associado ao selo [PSI] (token ctx_psi, RF-CAL-02).
	CtxPsi string `toml:"ctx_psi"`
	// CtxDoc identifica o contexto de Docência e Planejamento Acadêmico, selo [DOC] (token ctx_doc, RF-CAL-02).
	CtxDoc string `toml:"ctx_doc"`
	// CtxDev identifica o contexto de Programação e Base Técnica, selo [DEV] (token ctx_dev, RF-CAL-02).
	CtxDev string `toml:"ctx_dev"`
	// CtxTDAH identifica o contexto de Organização Diária e Suporte ao TDAH, selo [FOCO] (token ctx_tdah, RF-CAL-02).
	CtxTDAH string `toml:"ctx_tdah"`
	// CtxFiles identifica o contexto de Arquivos e Armazenamento, selo [ARQ] (token ctx_files, RF-CAL-02).
	CtxFiles string `toml:"ctx_files"`
	// StateOK indica sucesso, conclusão, módulo online ou cofre aberto (token state_ok, Seção 4.2).
	StateOK string `toml:"state_ok"`
	// StateWarn indica sobrecarga diária, aluno abaixo da média, tarefa zumbi ou disco ausente (token state_warn, RF-CAL-04, RF-DOC-04, RF-TDAH-07).
	StateWarn string `toml:"state_warn"`
	// StateErr indica erro crítico, conflito ou cofre clínico bloqueado (token state_err, RF-PSI-01).
	StateErr string `toml:"state_err"`
	// StateAI indica processamento ou resposta da IA local via Ollama (token state_ai, Seção 4.2).
	StateAI string `toml:"state_ai"`
}

// ThemeBorders configura os estilos de borda Box-Drawing (RNF-02, Seção 4.3) para
// cartões inativos, cartões focados e modais (ex.: "rounded" e "double"), reforçando
// a hierarquia de foco sem depender exclusivamente de cor.
type ThemeBorders struct {
	// Inactive define o estilo de borda de painéis sem foco (padrão: "rounded").
	Inactive string `toml:"inactive"`
	// Active define o estilo de borda do painel em foco ativo (padrão: "double").
	Active string `toml:"active"`
	// Modal define o estilo de borda de janelas modais flutuantes (padrão: "double").
	Modal string `toml:"modal"`
}

// paletteSection espelha a seção [palette] do TOML com as duas variantes de paleta:
// truecolor (hexadecimal 24 bits para SSH/emuladores modernos) e ansi16 (índices 0–15 para TTYs Linux).
type paletteSection struct {
	// TrueColor armazena os tokens da tabela [palette.truecolor].
	TrueColor Palette `toml:"truecolor"`
	// ANSI16 armazena os tokens da tabela [palette.ansi16].
	ANSI16 Palette `toml:"ansi16"`
}

// rawTheme é a estrutura intermediária decodificada diretamente do TOML (de arquivo
// ou de configs.DefaultThemeTOML), antes de resolver a paleta ativa em finalizeTheme.
type rawTheme struct {
	// Meta contém os metadados da seção [meta].
	Meta ThemeMeta `toml:"meta"`
	// Palette contém as duas variantes em [palette].
	Palette paletteSection `toml:"palette"`
	// Borders contém os estilos em [borders].
	Borders ThemeBorders `toml:"borders"`
}

// Theme representa a configuração visual carregada e a paleta de cores efetivamente
// selecionada para o terminal corrente (RNF-01, Seção 4.2 e 4.4). ActivePalette e
// IsANSI16 são derivados em tempo de carga (não vêm do TOML).
type Theme struct {
	// Meta guarda nome, flag de fallback 16 cores e largura máxima de leitura.
	Meta ThemeMeta `toml:"meta"`
	// TrueColor guarda a paleta de 24 bits decodificada de [palette.truecolor].
	TrueColor Palette `toml:"palette.truecolor"`
	// ANSI16 guarda a paleta de 16 cores decodificada de [palette.ansi16].
	ANSI16 Palette `toml:"palette.ansi16"`
	// Borders guarda a configuração de bordas de [borders].
	Borders ThemeBorders `toml:"borders"`
	// ActivePalette recebe ANSI16 quando IsANSI16 é true, ou TrueColor caso contrário.
	ActivePalette Palette `toml:"-"`
	// IsANSI16 indica se o tema foi resolvido para o perfil de 16 cores ANSI (RNF-01).
	IsANSI16 bool `toml:"-"`
}

// DetectANSI16 informa se o ambiente do terminal deve degradar de TrueColor (24 bits)
// para 16 cores ANSI (RNF-01 e RNF-06).
//
// Regras de detecção (após normalizar com TrimSpace e ToLower):
//   - Se term for "linux" (console virtual puro tty1–tty7), "dumb" ou vazio (""),
//     retorna true imediatamente — inclusive quando COLORTERM estiver definido,
//     garantindo que sessões com TERM=linux nunca recebam sequências 24-bit.
//   - Nos demais terminais (ex.: xterm-256color, tmux-256color), exige colorterm
//     igual a "truecolor" ou "24bit" para retornar false; qualquer outro valor
//     aciona a degradação segura para ANSI16.
func DetectANSI16(term, colorterm string) bool {
	t := strings.ToLower(strings.TrimSpace(term))
	ct := strings.ToLower(strings.TrimSpace(colorterm))

	if t == "linux" || t == "dumb" || t == "" {
		return true
	}
	return ct != "truecolor" && ct != "24bit"
}

// decodeDefaultRawTheme decodifica o tema padrão embutido no binário via go:embed
// (configs.DefaultThemeTOML, Seção 4.4), servindo de base tanto para a criação
// inicial do arquivo theme.toml quanto para preenchimento de fallbacks parciais.
func decodeDefaultRawTheme() (rawTheme, error) {
	var raw rawTheme
	if _, err := toml.Decode(string(configs.DefaultThemeTOML), &raw); err != nil {
		return rawTheme{}, fmt.Errorf("decode embedded default theme: %w", err)
	}
	return raw, nil
}

// defaultThemeInMemory devolve o tema padrão "Calm Focus" sem realizar E/S em disco
// (RNF-05). Tenta decodificar configs.DefaultThemeTOML; se falhar por qualquer motivo,
// utiliza valores completos codificados diretamente em Go (RNF-06: degradação segura).
func defaultThemeInMemory() *Theme {
	raw, err := decodeDefaultRawTheme()
	if err != nil {
		raw = rawTheme{
			Meta: ThemeMeta{
				Name:             "Calm Focus",
				Fallback16Colors: true,
				MaxReadingWidth:  78,
			},
			Palette: paletteSection{
				TrueColor: Palette{
					BgBase:        "#181825",
					BgSurface:     "#242436",
					BorderMuted:   "#45475A",
					BorderFocus:   "#B4BEFE",
					TextPrimary:   "#CDD6F4",
					TextSecondary: "#A6ADC8",
					TextMuted:     "#6C7086",
					CtxPsi:        "#A6E3A1",
					CtxDoc:        "#89B4FA",
					CtxDev:        "#FAB387",
					CtxTDAH:       "#CBA6F7",
					CtxFiles:      "#94E2D5",
					StateOK:       "#A6E3A1",
					StateWarn:     "#F9E2AF",
					StateErr:      "#F38BA8",
					StateAI:       "#F5C2E7",
				},
				ANSI16: Palette{
					BgBase:        "0",
					BgSurface:     "8",
					BorderMuted:   "8",
					BorderFocus:   "12",
					TextPrimary:   "15",
					TextSecondary: "7",
					TextMuted:     "8",
					CtxPsi:        "10",
					CtxDoc:        "12",
					CtxDev:        "11",
					CtxTDAH:       "13",
					CtxFiles:      "14",
					StateOK:       "2",
					StateWarn:     "3",
					StateErr:      "1",
					StateAI:       "13",
				},
			},
			Borders: ThemeBorders{
				Inactive: "rounded",
				Active:   "double",
				Modal:    "double",
			},
		}
	}
	return finalizeTheme(raw)
}

// mergePalette preenche em dst cada token semântico vazio (ou composto só de espaços)
// com o valor correspondente de fallback (proveniente de configs.DefaultThemeTOML),
// garantindo que um theme.toml parcial mantenha todas as cores de superfície, contexto
// (ctx_*) e estado (state_*) válidas (RNF-06).
func mergePalette(dst *Palette, fallback Palette) {
	if strings.TrimSpace(dst.BgBase) == "" {
		dst.BgBase = fallback.BgBase
	}
	if strings.TrimSpace(dst.BgSurface) == "" {
		dst.BgSurface = fallback.BgSurface
	}
	if strings.TrimSpace(dst.BorderMuted) == "" {
		dst.BorderMuted = fallback.BorderMuted
	}
	if strings.TrimSpace(dst.BorderFocus) == "" {
		dst.BorderFocus = fallback.BorderFocus
	}
	if strings.TrimSpace(dst.TextPrimary) == "" {
		dst.TextPrimary = fallback.TextPrimary
	}
	if strings.TrimSpace(dst.TextSecondary) == "" {
		dst.TextSecondary = fallback.TextSecondary
	}
	if strings.TrimSpace(dst.TextMuted) == "" {
		dst.TextMuted = fallback.TextMuted
	}
	if strings.TrimSpace(dst.CtxPsi) == "" {
		dst.CtxPsi = fallback.CtxPsi
	}
	if strings.TrimSpace(dst.CtxDoc) == "" {
		dst.CtxDoc = fallback.CtxDoc
	}
	if strings.TrimSpace(dst.CtxDev) == "" {
		dst.CtxDev = fallback.CtxDev
	}
	if strings.TrimSpace(dst.CtxTDAH) == "" {
		dst.CtxTDAH = fallback.CtxTDAH
	}
	if strings.TrimSpace(dst.CtxFiles) == "" {
		dst.CtxFiles = fallback.CtxFiles
	}
	if strings.TrimSpace(dst.StateOK) == "" {
		dst.StateOK = fallback.StateOK
	}
	if strings.TrimSpace(dst.StateWarn) == "" {
		dst.StateWarn = fallback.StateWarn
	}
	if strings.TrimSpace(dst.StateErr) == "" {
		dst.StateErr = fallback.StateErr
	}
	if strings.TrimSpace(dst.StateAI) == "" {
		dst.StateAI = fallback.StateAI
	}
}

// finalizeTheme constrói o Theme final e escolhe a paleta ativa (RNF-01):
// ativa ANSI16 (IsANSI16 = true, ActivePalette = ANSI16) quando Fallback16Colors
// está habilitado e DetectANSI16($TERM, $COLORTERM) indica terminal limitado;
// caso contrário, seleciona a paleta TrueColor (24 bits).
func finalizeTheme(raw rawTheme) *Theme {
	t := &Theme{
		Meta:      raw.Meta,
		TrueColor: raw.Palette.TrueColor,
		ANSI16:    raw.Palette.ANSI16,
		Borders:   raw.Borders,
	}

	if t.Meta.Fallback16Colors {
		t.IsANSI16 = DetectANSI16(os.Getenv("TERM"), os.Getenv("COLORTERM"))
	} else {
		t.IsANSI16 = false
	}

	if t.IsANSI16 {
		t.ActivePalette = t.ANSI16
	} else {
		t.ActivePalette = t.TrueColor
	}

	return t
}

// resolveConfigDir resolve o diretório de configuração do tema (RNF-08, Seção 4.4)
// na seguinte ordem de prioridade: argumento explícito configDir,
// $XDG_CONFIG_HOME/tui-workspace e, por fim, ~/.config/tui-workspace.
func resolveConfigDir(configDir string) (string, error) {
	if strings.TrimSpace(configDir) != "" {
		return configDir, nil
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "tui-workspace"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home dir: %w", err)
	}
	return filepath.Join(home, ".config", "tui-workspace"), nil
}

// LoadTheme carrega o theme.toml de configDir (ou do diretório XDG/home quando vazio,
// conforme RNF-08 e Seção 4.4). Se o arquivo não existir, cria o diretório e grava
// configs.DefaultThemeTOML (tema embutido "Calm Focus"), garantindo inicialização
// automática sem configuração manual (RNF-05). Metadados, estilos de borda e tokens
// ausentes ou vazios em arquivos parciais herdam o padrão de configs.DefaultThemeTOML
// via mergePalette, e a paleta ativa (TrueColor ou ANSI16) é resolvida por finalizeTheme
// (RNF-01 e RNF-06).
func LoadTheme(configDir string) (*Theme, error) {
	dir, err := resolveConfigDir(configDir)
	if err != nil {
		return nil, err
	}

	themePath := filepath.Join(dir, "theme.toml")
	if _, err := os.Stat(themePath); err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("stat theme file %s: %w", themePath, err)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create theme config dir %s: %w", dir, err)
		}
		if err := os.WriteFile(themePath, configs.DefaultThemeTOML, 0o644); err != nil {
			return nil, fmt.Errorf("write default theme %s: %w", themePath, err)
		}
	}

	data, err := os.ReadFile(themePath)
	if err != nil {
		return nil, fmt.Errorf("read theme file %s: %w", themePath, err)
	}

	defaults, err := decodeDefaultRawTheme()
	if err != nil {
		return nil, err
	}

	parsed := defaults
	if _, err := toml.Decode(string(data), &parsed); err != nil {
		return nil, fmt.Errorf("decode theme file %s: %w", themePath, err)
	}

	if strings.TrimSpace(parsed.Meta.Name) == "" {
		parsed.Meta.Name = defaults.Meta.Name
	}
	if parsed.Meta.MaxReadingWidth <= 0 {
		parsed.Meta.MaxReadingWidth = defaults.Meta.MaxReadingWidth
	}
	if strings.TrimSpace(parsed.Borders.Inactive) == "" {
		parsed.Borders.Inactive = defaults.Borders.Inactive
	}
	if strings.TrimSpace(parsed.Borders.Active) == "" {
		parsed.Borders.Active = defaults.Borders.Active
	}
	if strings.TrimSpace(parsed.Borders.Modal) == "" {
		parsed.Borders.Modal = defaults.Borders.Modal
	}

	mergePalette(&parsed.Palette.TrueColor, defaults.Palette.TrueColor)
	mergePalette(&parsed.Palette.ANSI16, defaults.Palette.ANSI16)

	return finalizeTheme(parsed), nil
}

// ConfigureLipgloss ajusta o perfil de cor global do lipgloss conforme a capacidade
// detectada do terminal (termenv.ANSI para 16 cores ou termenv.TrueColor para 24 bits,
// atendendo RNF-01). Receptor nil é ignorado com segurança (RNF-06).
func (t *Theme) ConfigureLipgloss() {
	if t == nil {
		return
	}
	if t.IsANSI16 {
		lipgloss.SetColorProfile(termenv.ANSI)
		return
	}
	lipgloss.SetColorProfile(termenv.TrueColor)
}
