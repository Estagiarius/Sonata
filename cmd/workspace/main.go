package main

import (
	"flag"
	"fmt"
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

type workspaceOptions struct {
	dryRunUI  bool
	dataDir   string
	configDir string
	vaultPath string
	ollamaURL string
}

type workspaceBundle struct {
	app      *core.App
	store    *db.SQLiteStore
	vault    *db.EncryptedVault
	bus      *core.InMemoryBus
	theme    *ui.Theme
	styles   *ui.Styles
	teaching *teaching.Module
	tdah     *tdah.Module
	calendar *calendar.Module
	health   *healthpsi.Module
}

func main() {
	opts := parseFlags(os.Args[1:])
	code, err := run(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tui-workspace error: %v\n", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

func parseFlags(args []string) workspaceOptions {
	fs := flag.NewFlagSet("tui-workspace", flag.ContinueOnError)
	var opts workspaceOptions
	fs.BoolVar(&opts.dryRunUI, "dry-run-ui", false, "Render all 7 modules non-interactively, validate RNF-02, and exit")
	fs.StringVar(&opts.dataDir, "data-dir", "", "Directory for core.db and local data (default $XDG_DATA_HOME/tui-workspace)")
	fs.StringVar(&opts.configDir, "config-dir", "", "Directory for theme.toml (default $XDG_CONFIG_HOME/tui-workspace)")
	fs.StringVar(&opts.vaultPath, "vault-path", vault.DefaultMountPoint, "External clinical vault mountpoint")
	fs.StringVar(&opts.ollamaURL, "ollama-url", ollama.DefaultBaseURL, "Local Ollama base URL")
	_ = fs.Parse(args)
	return opts
}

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

	theme, err := ui.LoadTheme(configDir)
	if err != nil {
		return nil, fmt.Errorf("load theme: %w", err)
	}
	theme.ConfigureLipgloss()
	styles := ui.NewStyles(theme)

	bus := core.NewEventBus()
	wireGlobalAutomations(bus)

	coreDBPath := filepath.Join(dataDir, "core.db")
	store, err := db.OpenSQLiteStore(coreDBPath, vaultPath)
	if err != nil {
		return nil, fmt.Errorf("open core.db: %w", err)
	}
	if err := store.SeedDefaultsIfEmpty(time.Now().Format("2006-01-02")); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("seed defaults: %w", err)
	}

	guard := vault.NewMountGuard(vaultPath, autoLock, mountsFile)
	clinicalVault := db.NewEncryptedVault(guard, bus)
	aiClient := ollama.NewClient(opts.ollamaURL, nil)

	startDir, err := os.Getwd()
	if err != nil || strings.TrimSpace(startDir) == "" {
		startDir = "/"
	}

	exportsDir := filepath.Join(dataDir, "exports")
	_ = os.MkdirAll(exportsDir, 0o755)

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
		Styles:    styles,
		Bus:       bus,
		Coding:    store,
		Search:    store,
		Links:     store,
		RepoRoots: []string{startDir},
	})

	tdahMod := tdah.New(tdah.Config{
		Styles:       styles,
		Bus:          bus,
		Tasks:        store,
		AI:           aiClient,
		Search:       store,
		FocusMinutes: 25,
		BreakMinutes: 5,
	})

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

	bundle, err := buildWorkspace(opts, vault.DefaultMountsFile, vault.DefaultAutoLockDuration)
	if err != nil {
		return 1, err
	}
	defer func() {
		bundle.vault.Lock()
		_ = bundle.store.Close()
	}()

	if opts.dryRunUI {
		return runDryRunUI(bundle)
	}

	prog := tea.NewProgram(bundle.app, tea.WithAltScreen())
	if _, err := prog.Run(); err != nil {
		return 1, fmt.Errorf("run tea program: %w", err)
	}
	return 0, nil
}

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

	// Return to Dashboard at 100x30 for output inspection.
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
