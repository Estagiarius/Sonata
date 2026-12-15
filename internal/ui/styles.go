package ui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
)

// Styles agrupa os estilos Lipgloss pré-compilados derivados da paleta ativa do Theme
// (Seção 4.2). Compilar os estilos uma única vez na inicialização evita alocações a cada
// quadro de renderização (RNF-05) e centraliza os tokens semânticos de superfície,
// tipografia, contexto e estado para que widgets e módulos não dependam de cores literais (RNF-01).
type Styles struct {
	// Theme guarda a referência ao tema carregado (incluindo Meta, Borders e IsANSI16).
	Theme *Theme

	// Base estiliza o fundo principal da aplicação com texto primário (bg_base + text_primary).
	Base lipgloss.Style
	// Surface estiliza superfícies elevadas como painéis e fundo de modais (bg_surface + text_primary).
	Surface lipgloss.Style
	// TextPrimary estiliza títulos e conteúdo principal de leitura (text_primary).
	TextPrimary lipgloss.Style
	// TextSecondary estiliza subtítulos, datas, rótulos e descrições (text_secondary).
	TextSecondary lipgloss.Style
	// TextMuted estiliza placeholders, itens concluídos e separadores discretos, aplicando Faint em ANSI16 (text_muted).
	TextMuted lipgloss.Style
	// BorderMuted estiliza bordas de cards inativos e divisores, com atributo Dim/Faint em ANSI16 (border_muted).
	BorderMuted lipgloss.Style
	// BorderFocus estiliza bordas de elementos em foco ativo com negrito (border_focus, Bold).
	BorderFocus lipgloss.Style

	// TitleFocused estiliza o título em destaque de cards focados e do relógio no cabeçalho (text_primary, Bold).
	TitleFocused lipgloss.Style
	// TitleMuted estiliza o título de cards inativos sem foco (text_secondary).
	TitleMuted lipgloss.Style

	// CtxPsi aplica a cor semântica de Saúde & Psicologia (token ctx_psi, RF-CAL-02).
	CtxPsi lipgloss.Style
	// CtxDoc aplica a cor semântica de Docência & Aulas (token ctx_doc, RF-CAL-02).
	CtxDoc lipgloss.Style
	// CtxDev aplica a cor semântica de Programação & Código (token ctx_dev, RF-CAL-02).
	CtxDev lipgloss.Style
	// CtxTDAH aplica a cor semântica de Organização & TDAH (token ctx_tdah, RF-CAL-02).
	CtxTDAH lipgloss.Style
	// CtxFiles aplica a cor semântica de Arquivos & Sistema (token ctx_files, RF-CAL-02).
	CtxFiles lipgloss.Style

	// StateOK aplica a cor semântica de sucesso, concluído ou serviço online (token state_ok, Seção 4.2).
	StateOK lipgloss.Style
	// StateWarn aplica a cor semântica de alerta, sobrecarga ou tarefa zumbi (token state_warn, RF-CAL-04, RF-DOC-04, RF-TDAH-07).
	StateWarn lipgloss.Style
	// StateErr aplica a cor semântica de erro ou cofre clínico bloqueado (token state_err, RF-PSI-01).
	StateErr lipgloss.Style
	// StateAI aplica a cor semântica de processamento ou resposta do Ollama local (token state_ai, Seção 4.2).
	StateAI lipgloss.Style

	// HeaderBar estiliza a barra de status superior fixa sobre bg_surface (Seção 4.3).
	HeaderBar lipgloss.Style
	// FooterBar estiliza a barra de atalhos inferior dinâmica sobre bg_base (Seção 4.3).
	FooterBar lipgloss.Style
	// SelectedRow destaca a linha selecionada em listas e tabelas com bg_surface e negrito (Seção 4.3).
	SelectedRow lipgloss.Style
	// Dimmed aplica efeito esmaecido (Faint) no fundo da tela ao sobrepor modais (Seção 4.3).
	Dimmed lipgloss.Style
}

// NewStyles compila todos os estilos Lipgloss a partir de t (RNF-05).
// Quando t é nil, instancia um Theme padrão em memória via defaultThemeInMemory
// (derivado de configs.DefaultThemeTOML); quando t.ActivePalette está vazia,
// preenche os tokens ausentes via mergePalette de acordo com t.IsANSI16.
// Em modo ANSI16 (RNF-01), TextMuted e BorderMuted recebem Faint(true) para preservar
// hierarquia visual nos 16 tons de TTYs Linux sem depender de TrueColor (RNF-06).
func NewStyles(t *Theme) *Styles {
	if t == nil {
		t = defaultThemeInMemory()
	}

	p := t.ActivePalette
	if p == (Palette{}) {
		if t.IsANSI16 {
			p = t.ANSI16
		} else {
			p = t.TrueColor
		}
		def := defaultThemeInMemory()
		if t.IsANSI16 {
			mergePalette(&p, def.ANSI16)
		} else {
			mergePalette(&p, def.TrueColor)
		}
	}

	return &Styles{
		Theme: t,

		Base:          lipgloss.NewStyle().Background(lipgloss.Color(p.BgBase)).Foreground(lipgloss.Color(p.TextPrimary)),
		Surface:       lipgloss.NewStyle().Background(lipgloss.Color(p.BgSurface)).Foreground(lipgloss.Color(p.TextPrimary)),
		TextPrimary:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.TextPrimary)),
		TextSecondary: lipgloss.NewStyle().Foreground(lipgloss.Color(p.TextSecondary)),
		TextMuted:     lipgloss.NewStyle().Foreground(lipgloss.Color(p.TextMuted)).Faint(t.IsANSI16),
		BorderMuted:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.BorderMuted)).Faint(t.IsANSI16),
		BorderFocus:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.BorderFocus)).Bold(true),

		TitleFocused: lipgloss.NewStyle().Foreground(lipgloss.Color(p.TextPrimary)).Bold(true),
		TitleMuted:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.TextSecondary)),

		CtxPsi:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.CtxPsi)),
		CtxDoc:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.CtxDoc)),
		CtxDev:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.CtxDev)),
		CtxTDAH:  lipgloss.NewStyle().Foreground(lipgloss.Color(p.CtxTDAH)),
		CtxFiles: lipgloss.NewStyle().Foreground(lipgloss.Color(p.CtxFiles)),

		StateOK:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.StateOK)),
		StateWarn: lipgloss.NewStyle().Foreground(lipgloss.Color(p.StateWarn)),
		StateErr:  lipgloss.NewStyle().Foreground(lipgloss.Color(p.StateErr)),
		StateAI:   lipgloss.NewStyle().Foreground(lipgloss.Color(p.StateAI)),

		HeaderBar:   lipgloss.NewStyle().Background(lipgloss.Color(p.BgSurface)).Foreground(lipgloss.Color(p.TextPrimary)),
		FooterBar:   lipgloss.NewStyle().Background(lipgloss.Color(p.BgBase)).Foreground(lipgloss.Color(p.TextSecondary)),
		SelectedRow: lipgloss.NewStyle().Background(lipgloss.Color(p.BgSurface)).Foreground(lipgloss.Color(p.TextPrimary)).Bold(true),
		Dimmed:      lipgloss.NewStyle().Foreground(lipgloss.Color(p.TextMuted)).Faint(true),
	}
}

// ContextStyle devolve o estilo semântico de um token ou código de domínio de contexto
// (ctx_psi, ctx_doc, ctx_dev, ctx_tdah/foco, ctx_files/arq e respectivos nomes de módulo,
// conforme RF-CAL-02 e Seção 4.2). Tokens desconhecidos recaem em TextSecondary e um
// receptor nil devolve um estilo vazio, garantindo degradação segura (RNF-06).
func (s *Styles) ContextStyle(token string) lipgloss.Style {
	if s == nil {
		return lipgloss.NewStyle()
	}
	switch strings.ToLower(strings.TrimSpace(token)) {
	case "ctx_psi", "ctx.psi", "psi", "health_psi":
		return s.CtxPsi
	case "ctx_doc", "ctx.doc", "doc", "teaching":
		return s.CtxDoc
	case "ctx_dev", "ctx.dev", "dev", "coding":
		return s.CtxDev
	case "ctx_tdah", "ctx.tdah", "tdah", "foco":
		return s.CtxTDAH
	case "ctx_files", "ctx.files", "arq", "files":
		return s.CtxFiles
	default:
		return s.TextSecondary
	}
}

// ContextBadge devolve o selo ASCII entre colchetes correspondente ao contexto ctx
// ("[PSI]", "[DOC]", "[DEV]", "[FOCO]", "[ARQ]" ou "[PESSOAL]"; contextos desconhecidos
// resultam em "[---]"). Usa estritamente ASCII para cumprir o RNF-02 e evitar dependência
// exclusiva de cor na distinção semântica (RF-CAL-02 e acessibilidade cognitiva).
func (s *Styles) ContextBadge(ctx string) string {
	switch strings.ToUpper(strings.TrimSpace(ctx)) {
	case "PSI", "CTX_PSI", "CTX.PSI", "HEALTH_PSI":
		return "[PSI]"
	case "DOC", "CTX_DOC", "CTX.DOC", "TEACHING":
		return "[DOC]"
	case "DEV", "CTX_DEV", "CTX.DEV", "CODING":
		return "[DEV]"
	case "TDAH", "FOCO", "CTX_TDAH", "CTX.TDAH":
		return "[FOCO]"
	case "ARQ", "FILES", "CTX_FILES", "CTX.FILES":
		return "[ARQ]"
	case "PESSOAL", "PERSONAL":
		return "[PESSOAL]"
	default:
		return "[---]"
	}
}

// StripANSI remove apenas sequências de escape ANSI bem-formadas e devidamente
// terminadas (CSI com parâmetros/intermediários 0x20..0x3F e byte final 0x40..0x7E,
// OSC terminado por BEL ou ST, DCS/SOS/PM/APC terminados por ST e ESC de 2 ou mais
// bytes com intermediários 0x20..0x2F e byte final 0x30..0x7E). Sequências truncadas,
// não terminadas, quebras de linha após ESC ou lead bytes UTF-8 permanecem intactos
// na string resultante para medição fiel e rejeição por ValidateRNF02 (RNF-02 e RNF-04).
func StripANSI(s string) string {
	if !strings.ContainsRune(s, '\x1b') {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))

	i := 0
	for i < len(s) {
		if s[i] != '\x1b' {
			b.WriteByte(s[i])
			i++
			continue
		}

		if i+1 >= len(s) {
			b.WriteByte(s[i])
			i++
			break
		}

		switch s[i+1] {
		case '[': // CSI: ESC [ (0x20..0x3F)* (0x40..0x7E)
			j := i + 2
			for j < len(s) && s[j] >= 0x20 && s[j] <= 0x3F {
				j++
			}
			if j < len(s) && s[j] >= 0x40 && s[j] <= 0x7E {
				i = j + 1
				continue
			}
			b.WriteByte(s[i])
			i++

		case ']': // OSC: ESC ] ... terminado exclusivamente por BEL (\x07) ou ST (ESC \)
			j := i + 2
			terminated := false
			for j < len(s) {
				if s[j] == '\x07' {
					i = j + 1
					terminated = true
					break
				}
				if s[j] == '\x1b' {
					if j+1 < len(s) && s[j+1] == '\\' {
						i = j + 2
						terminated = true
					}
					break
				}
				if s[j] == '\n' || s[j] == '\r' || s[j] == 0x18 || s[j] == 0x1a {
					break
				}
				j++
			}
			if terminated {
				continue
			}
			b.WriteByte(s[i])
			i++

		case 'P', 'X', '^', '_': // DCS, SOS, PM, APC terminados exclusivamente por ST (ESC \)
			j := i + 2
			terminated := false
			for j < len(s) {
				if s[j] == '\x1b' {
					if j+1 < len(s) && s[j+1] == '\\' {
						i = j + 2
						terminated = true
					}
					break
				}
				if s[j] == 0x18 || s[j] == 0x1a {
					break
				}
				j++
			}
			if terminated {
				continue
			}
			b.WriteByte(s[i])
			i++

		default:
			// Sequência ESC padrão: zero ou mais bytes intermediários (0x20..0x2F) seguidos de byte final (0x30..0x7E).
			j := i + 1
			for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2F {
				j++
			}
			if j < len(s) && s[j] >= 0x30 && s[j] <= 0x7E {
				i = j + 1
				continue
			}
			b.WriteByte(s[i])
			i++
		}
	}

	return b.String()
}

// ValidateRNF02 garante a conformidade estrita com o RNF-02 (Zero Dependência de Fontes
// Especiais): após remover apenas sequências ANSI bem-formadas via StripANSI, inspeciona
// toda a string s verificando que cada caractere pertence exclusivamente ao conjunto ASCII
// imprimível (0x20..0x7E), '\n', '\t', Box-Drawing (U+2500..U+257F) ou Block Elements
// (U+2580..U+259F). Sequências ANSI truncadas/não terminadas, UTF-8 inválido ou qualquer
// glifo proibido (emojis, Nerd Fonts, spinners Braille, setas/círculos fora da faixa ou
// acentos na UI) retornam erro apontando a posição exata em bytes/runes e o codepoint encontrado.
func ValidateRNF02(s string) error {
	clean := StripANSI(s)
	runeIdx := 0
	for pos := 0; pos < len(clean); {
		r, size := utf8.DecodeRuneInString(clean[pos:])
		if r == utf8.RuneError && size <= 1 {
			return fmt.Errorf("RNF-02 violation at byte %d (rune %d): invalid UTF-8 byte 0x%02X", pos, runeIdx, clean[pos])
		}
		if !isAllowedRNF02Rune(r) {
			return fmt.Errorf("RNF-02 violation at byte %d (rune %d): forbidden rune %q (U+%04X)", pos, runeIdx, r, r)
		}
		pos += size
		runeIdx++
	}
	return nil
}

// isAllowedRNF02Rune informa se r pertence ao conjunto de runes permitido pelo RNF-02
// ('\n', '\t', ASCII imprimível 0x20..0x7E e faixas Box-Drawing/Block Elements U+2500..U+259F).
func isAllowedRNF02Rune(r rune) bool {
	if r == '\n' || r == '\t' {
		return true
	}
	if r >= 0x20 && r <= 0x7E {
		return true
	}
	if r >= 0x2500 && r <= 0x259F {
		return true
	}
	return false
}
