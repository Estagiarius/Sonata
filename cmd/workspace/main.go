package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/core"
	"tui-workspace/internal/infra/db"
	"tui-workspace/internal/infra/ollama"
	"tui-workspace/internal/infra/vault"
	"tui-workspace/internal/modules/calendar"
	"tui-workspace/internal/modules/coding"
	"tui-workspace/internal/modules/dashboard"
	"tui-workspace/internal/modules/files"
	healthpsi "tui-workspace/internal/modules/health_psi"
	"tui-workspace/internal/modules/tdah"
	"tui-workspace/internal/modules/teaching"
	"tui-workspace/internal/ui"
)

// workspaceOptions reúne os parâmetros de linha de comando aceitos pelo
// binário tui-workspace para execução interativa ou verificação dry-run.
type workspaceOptions struct {
	// dryRunUI renderiza os 7 módulos sem interface interativa, valida RNF-02 e encerra.
	dryRunUI bool
	// dataDir sobrescreve o diretório de persistência de core.db e exportações (RNF-08).
	dataDir string
	// configDir sobrescreve o diretório de configuração onde reside theme.toml.
	configDir string
	// vaultPath define o ponto de montagem externo do Cofre Clínico (RF-PSI-01).
	vaultPath string
	// ollamaURL define a URL base do serviço local Ollama (RF-DOC-06, RNF-06).
	ollamaURL string
	// terminalOut injeta um io.Writer serializado para OSC 52 e BEL (opcional em testes, RNF-07).
	terminalOut io.Writer
}

// workspaceBundle agrupa o modelo raiz App e os componentes concretos montados
// por buildWorkspace para execução principal ou inspeção nos testes de QA.
type workspaceBundle struct {
	// app é o modelo raiz Bubble Tea que hospeda os módulos e modais globais.
	app *core.App
	// store é o repositório SQLite principal (core.db).
	store *db.SQLiteStore
	// vault é o controlador criptográfico e de isolamento do Cofre Clínico.
	vault *db.EncryptedVault
	// bus é o barramento de eventos em memória compartilhado entre os módulos.
	bus *core.InMemoryBus
	// theme é o tema carregado com detecção automática TrueColor/ANSI 16 (RNF-01).
	theme *ui.Theme
	// styles são os estilos Lipgloss derivados de theme.
	styles *ui.Styles
	// teaching é a referência direta ao módulo de Docência (útil nos testes de QA).
	teaching *teaching.Module
	// tdah é a referência direta ao módulo TDAH (útil nos testes de QA).
	tdah *tdah.Module
	// calendar é a referência direta ao módulo de Calendário.
	calendar *calendar.Module
	// health é a referência direta ao módulo de Saúde & PSI (útil nos testes de QA).
	health *healthpsi.Module
}

// main é o ponto de entrada do binário: interpreta as flags de CLI, executa o
// workspace via run e finaliza o processo com o código de saída apropriado.
func main() {
	opts, err := parseFlags(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		os.Exit(2)
	}
	code, err := run(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tui-workspace error: %v\n", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

// parseFlags interpreta os argumentos de linha de comando usando FlagSet com
// ContinueOnError para suportar chamadas tanto da CLI quanto de testes,
// retornando flag.ErrHelp para -h/--help ou erro de parsing para flags inválidas.
func parseFlags(args []string) (workspaceOptions, error) {
	fs := flag.NewFlagSet("tui-workspace", flag.ContinueOnError)
	var opts workspaceOptions
	fs.BoolVar(&opts.dryRunUI, "dry-run-ui", false, "Render all 7 modules non-interactively, validate RNF-02, and exit")
	fs.StringVar(&opts.dataDir, "data-dir", "", "Directory for core.db and local data (default $XDG_DATA_HOME/tui-workspace)")
	fs.StringVar(&opts.configDir, "config-dir", "", "Directory for theme.toml (default $XDG_CONFIG_HOME/tui-workspace)")
	fs.StringVar(&opts.vaultPath, "vault-path", vault.DefaultMountPoint, "External clinical vault mountpoint")
	fs.StringVar(&opts.ollamaURL, "ollama-url", ollama.DefaultBaseURL, "Local Ollama base URL")
	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	return opts, nil
}

// resolveDataDir determina o diretório de dados persistentes seguindo a
// convenção XDG ($XDG_DATA_HOME/tui-workspace ou ~/.local/share/tui-workspace)
// para portabilidade e backup via Git (RNF-08).
func resolveDataDir(explicit string) (string, error) {
	if p := strings.TrimSpace(explicit); p != "" {
		return p, nil
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, "tui-workspace"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "tui-workspace"), nil
}

// resolveConfigDir determina o diretório de configuração do tema seguindo
// $XDG_CONFIG_HOME/tui-workspace ou ~/.config/tui-workspace (Seção 4.4).
func resolveConfigDir(explicit string) (string, error) {
	if p := strings.TrimSpace(explicit); p != "" {
		return p, nil
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "tui-workspace"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "tui-workspace"), nil
}

// buildWorkspace realiza a composição de dependências (Onda 3): carrega o tema
// com fallback ANSI 16 (RNF-01), inicia o EventBus e suas automações, abre
// core.db com seed inicial idempotente, configura a guarda do Cofre Clínico e
// o cliente Ollama, instancia os 7 módulos isolados na ordem Alt+1..7 e monta
// o modelo raiz core.App (RF-CORE-01, RF-CORE-05, RNF-05, RNF-06).
func buildWorkspace(opts workspaceOptions, mountsFile string, autoLock time.Duration) (*workspaceBundle, error) {
	dataDir, err := resolveDataDir(opts.dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve data dir: %w", err)
	}
	configDir, err := resolveConfigDir(opts.configDir)
	if err != nil {
		return nil, fmt.Errorf("resolve config dir: %w", err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}

	vaultPath := strings.TrimSpace(opts.vaultPath)
	if vaultPath == "" {
		vaultPath = vault.DefaultMountPoint
	}

	// Carrega theme.toml (criando a partir do embed se inexistente) e ajusta o perfil Lipgloss.
	theme, err := ui.LoadTheme(configDir)
	if err != nil {
		return nil, fmt.Errorf("load theme: %w", err)
	}
	theme.ConfigureLipgloss()
	styles := ui.NewStyles(theme)

	bus := core.NewEventBus()

	// Abre o banco principal não clínico e popula dados iniciais apenas se estiver vazio.
	coreDBPath := filepath.Join(dataDir, "core.db")
	store, err := db.OpenSQLiteStore(coreDBPath, vaultPath)
	if err != nil {
		return nil, fmt.Errorf("open core.db: %w", err)
	}
	if err := store.SeedDefaultsIfEmpty(time.Now().Format("2006-01-02")); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("seed defaults: %w", err)
	}

	// Inicializa a barreira física do Cofre Clínico e o cliente assíncrono do Ollama.
	guard := vault.NewMountGuard(vaultPath, autoLock, mountsFile)
	clinicalVault := db.NewEncryptedVault(guard, bus)
	aiClient := ollama.NewClient(opts.ollamaURL, nil)

	startDir, err := os.Getwd()
	if err != nil || strings.TrimSpace(startDir) == "" {
		startDir = "/"
	}

	exportsDir := filepath.Join(dataDir, "exports")
	_ = os.MkdirAll(exportsDir, 0o755)

	// Instancia cada módulo consumindo apenas contracts, ui e infra via interfaces.
	dashMod := dashboard.New(dashboard.Config{
		Styles:   styles,
		Bus:      bus,
		Tasks:    store,
		Calendar: store,
		Health:   store,
		Vault:    clinicalVault,
		AI:       aiClient,
		RootPath: "/",
	})

	calMod := calendar.New(calendar.Config{
		Styles:            styles,
		Bus:               bus,
		Calendar:          store,
		Links:             store,
		ICSExportDir:      exportsDir,
		DailyLimitHours:   8.0,
		TransitionMinutes: 15,
	})

	filesMod := files.New(files.Config{
		Styles:          styles,
		Bus:             bus,
		Bookmarks:       store,
		Search:          store,
		StartDir:        startDir,
		VaultMountPoint: vaultPath,
		MountsFile:      mountsFile,
	})

	psiMod := healthpsi.New(healthpsi.Config{
		Styles: styles,
		Bus:    bus,
		Vault:  clinicalVault,
		Health: store,
	})

	teachMod := teaching.New(teaching.Config{
		Styles:   styles,
		Bus:      bus,
		Teaching: store,
		AI:       aiClient,
		Search:   store,
		Links:    store,
	})

	codeMod := coding.New(coding.Config{
		Styles:      styles,
		Bus:         bus,
		Coding:      store,
		Search:      store,
		Links:       store,
		RepoRoots:   []string{startDir},
		TerminalOut: opts.terminalOut,
	})

	tdahMod := tdah.New(tdah.Config{
		Styles:       styles,
		Bus:          bus,
		Tasks:        store,
		AI:           aiClient,
		Search:       store,
		FocusMinutes: 25,
		BreakMinutes: 5,
		TerminalOut:  opts.terminalOut,
	})

	// Registra os 7 módulos na ordem canônica dos atalhos Alt+1..Alt+7 (RF-CORE-01).
	registry := core.NewRegistry(
		dashMod,
		calMod,
		filesMod,
		psiMod,
		teachMod,
		codeMod,
		tdahMod,
	)

	app := core.NewApp(core.AppConfig{
		Styles:        styles,
		Bus:           bus,
		Registry:      registry,
		Tasks:         store,
		Calendar:      store,
		Search:        store,
		Vault:         clinicalVault,
		AI:            aiClient,
		InitialWidth:  100,
		InitialHeight: 30,
	})
	wireGlobalAutomations(bus)

	return &workspaceBundle{
		app:      app,
		store:    store,
		vault:    clinicalVault,
		bus:      bus,
		theme:    theme,
		styles:   styles,
		teaching: teachMod,
		tdah:     tdahMod,
		calendar: calMod,
		health:   psiMod,
	}, nil
}

// wireGlobalAutomations conecta as regras globais de automação entre módulos
// no EventBus sem criar dependências diretas entre pacotes de módulos (RF-CORE-04).
//
// Regra EvtLessonCompleted -> EvtNavigateModule: quando o usuário marca uma
// aula (contexto DOC) como "Ministrada" no módulo Calendário (ModCalendar), esta
// automação solicita a navegação para o módulo Docência (ModTeaching) com
// SubAction "diary", abrindo o Diário de Classe pós-aula (RF-DOC-03). O filtro
// ev.Source != contracts.ModCalendar evita disparos redundantes quando o próprio
// módulo de Docência publica EvtLessonCompleted já estando ativo na tela.
func wireGlobalAutomations(bus *core.InMemoryBus) {
	if bus == nil {
		return
	}
	bus.Subscribe(contracts.EvtLessonCompleted, func(ev contracts.DomainEvent) {
		if ev.Source != contracts.ModCalendar {
			return
		}
		bus.Publish(contracts.DomainEvent{
			Topic:     contracts.EvtNavigateModule,
			Source:    contracts.ModCalendar,
			Timestamp: time.Now(),
			Payload: contracts.NavigateModulePayload{
				Target:    contracts.ModTeaching,
				SubAction: "diary",
			},
		})
	})
}

// run inicializa o ambiente de execução (criando diretórios temporários isolados
// quando --dry-run-ui está ativo para não sujar o perfil real do usuário),
// garante o trancamento do Cofre Clínico e fechamento do SQLite ao encerrar
// (RF-PSI-03) e inicia o loop TEA ou a inspeção dry-run.
func run(opts workspaceOptions) (int, error) {
	var tempCleanupDirs []string
	defer func() {
		for _, d := range tempCleanupDirs {
			_ = os.RemoveAll(d)
		}
	}()

	if opts.dryRunUI {
		if strings.TrimSpace(opts.dataDir) == "" {
			tmpData, err := os.MkdirTemp("", "tui-workspace-dryrun-data-*")
			if err != nil {
				return 1, err
			}
			opts.dataDir = tmpData
			tempCleanupDirs = append(tempCleanupDirs, tmpData)
		}
		if strings.TrimSpace(opts.configDir) == "" {
			tmpCfg, err := os.MkdirTemp("", "tui-workspace-dryrun-cfg-*")
			if err != nil {
				return 1, err
			}
			opts.configDir = tmpCfg
			tempCleanupDirs = append(tempCleanupDirs, tmpCfg)
		}
	}

	var teaOpts []tea.ProgramOption
	teaOpts = append(teaOpts, tea.WithAltScreen())
	if !opts.dryRunUI {
		if opts.terminalOut == nil {
			syncOut := ui.NewSyncTTYOutput(os.Stdout)
			opts.terminalOut = syncOut
			teaOpts = append(teaOpts, tea.WithOutput(syncOut))
		} else {
			teaOpts = append(teaOpts, tea.WithOutput(opts.terminalOut))
		}
	}

	bundle, err := buildWorkspace(opts, vault.DefaultMountsFile, vault.DefaultAutoLockDuration)
	if err != nil {
		return 1, err
	}
	defer func() {
		if bundle.app != nil {
			bundle.app.Close()
		}
		if bundle.calendar != nil {
			bundle.calendar.Close()
		}
		bundle.vault.Lock()
		_ = bundle.store.Close()
	}()

	if opts.dryRunUI {
		return runDryRunUI(bundle)
	}

	prog := tea.NewProgram(bundle.app, teaOpts...)
	if _, err := prog.Run(); err != nil {
		return 1, fmt.Errorf("run tea program: %w", err)
	}
	return 0, nil
}

// runDryRunUI percorre não interativamente todas as 7 abas (Alt+1..7) nas
// resoluções 80x24 e 100x30 validando estritamente a ausência de glifos fora
// do padrão RNF-02, retorna ao Dashboard (100x30) e imprime o diagnóstico do
// perfil de cores detectado (TrueColor ou ANSI16, RNF-01, RNF-04).
func runDryRunUI(bundle *workspaceBundle) (int, error) {
	sizes := []struct {
		w, h int
	}{
		{80, 24},
		{100, 30},
	}

	for _, sz := range sizes {
		_, _ = bundle.app.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		for idx := 0; idx < bundle.app.Registry().Count(); idx++ {
			key := rune('1' + idx)
			_, _ = bundle.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}, Alt: true})
			view := bundle.app.View()
			if err := ui.ValidateRNF02(view); err != nil {
				return 1, fmt.Errorf("RNF-02 validation failed on tab %d (%dx%d): %w", idx+1, sz.w, sz.h, err)
			}
		}
	}

	// Retorna ao Dashboard em 100x30 para exibição na saída do dry-run.
	_, _ = bundle.app.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	_, _ = bundle.app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'1'}, Alt: true})
	dashView := bundle.app.View()
	if err := ui.ValidateRNF02(dashView); err != nil {
		return 1, fmt.Errorf("RNF-02 validation failed on dashboard: %w", err)
	}

	profile := "TrueColor"
	if bundle.theme.IsANSI16 {
		profile = "ANSI16"
	}

	fmt.Printf("TUI-WORKSPACE DRY-RUN OK\n")
	fmt.Printf("Profile: %s | Modules: %d | VaultMount: %s | Size: 100x30\n",
		profile, bundle.app.Registry().Count(), bundle.vault.MountPoint())
	fmt.Println(strings.Repeat("-", 80))
	fmt.Println(dashView)
	return 0, nil
}
