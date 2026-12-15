package files

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tui-workspace/internal/contracts"
	"tui-workspace/internal/ui/components"
)

// loadBookmarksCmd carrega assincronamente os favoritos persistidos no BookmarkStore (RF-ARQ-04, RNF-05).
func (m *Module) loadBookmarksCmd() tea.Cmd {
	store := m.cfg.Bookmarks
	if store == nil {
		return nil
	}
	return func() tea.Msg {
		items, err := store.ListBookmarks()
		errStr := ""
		if err != nil {
			errStr = sanitizeSingleLine(err.Error())
		}
		return bookmarksLoadedMsg{
			items: items,
			err:   errStr,
		}
	}
}

// addBookmarkCmd grava um favorito para targetPath e indexa no SearchRegistry apenas se
// estiver fora do ponto de montagem do Cofre Clínico (RF-ARQ-04, RF-PSI-06).
func (m *Module) addBookmarkCmd(targetPath string) tea.Cmd {
	cleanPath := filepath.Clean(targetPath)
	alias := sanitizeSingleLine(filepath.Base(cleanPath))
	if alias == "" || alias == "." {
		alias = sanitizeSingleLine(cleanPath)
	}
	store := m.cfg.Bookmarks
	search := m.cfg.Search
	vaultMount := m.cfg.VaultMountPoint

	return func() tea.Msg {
		bm := contracts.FileBookmark{
			Path:      cleanPath,
			Alias:     alias,
			Tags:      []string{"arq"},
			CreatedAt: time.Now(),
		}

		if store != nil {
			saved, err := store.AddBookmark(bm)
			if err != nil {
				return bookmarkAddedMsg{err: sanitizeSingleLine(err.Error())}
			}
			bm = saved
		}

		vaulted := isInsideVault(cleanPath, vaultMount)
		indexed := false
		// RF-PSI-06: NUNCA indexar arquivos dentro de VaultMountPoint no SearchRegistry global.
		if !vaulted && search != nil {
			if err := search.Upsert(contracts.SearchItem{
				ID:         "file:" + cleanPath,
				Module:     contracts.ModFiles,
				EntityType: "file",
				Title:      alias,
				Snippet:    cleanPath,
				Tags:       bm.Tags,
			}); err == nil {
				indexed = true
			}
		}

		return bookmarkAddedMsg{
			item:    bm,
			indexed: indexed,
			vaulted: vaulted,
		}
	}
}

// removeBookmarkCmd remove o favorito do BookmarkStore e limpa a entrada correspondente do SearchRegistry (RF-ARQ-04).
func (m *Module) removeBookmarkCmd(bm contracts.FileBookmark) tea.Cmd {
	store := m.cfg.Bookmarks
	search := m.cfg.Search
	vaultMount := m.cfg.VaultMountPoint
	cleanPath := filepath.Clean(bm.Path)

	return func() tea.Msg {
		if store != nil && bm.ID > 0 {
			if err := store.RemoveBookmark(bm.ID); err != nil {
				return bookmarkRemovedMsg{
					id:   bm.ID,
					path: cleanPath,
					err:  sanitizeSingleLine(err.Error()),
				}
			}
		}
		if search != nil && !isInsideVault(cleanPath, vaultMount) {
			_ = search.Delete("file:" + cleanPath)
		}
		return bookmarkRemovedMsg{
			id:   bm.ID,
			path: cleanPath,
		}
	}
}

// clampBookmarkCursor mantém o cursor e o deslocamento de rolagem do modal de favoritos dentro dos limites.
func (m *Module) clampBookmarkCursor(visibleRows int) {
	if len(m.bookmarks) == 0 {
		m.bookmarkCursor = 0
		m.bookmarkScroll = 0
		return
	}
	if m.bookmarkCursor < 0 {
		m.bookmarkCursor = 0
	}
	if m.bookmarkCursor >= len(m.bookmarks) {
		m.bookmarkCursor = len(m.bookmarks) - 1
	}
	if visibleRows < 1 {
		visibleRows = 1
	}
	if m.bookmarkCursor < m.bookmarkScroll {
		m.bookmarkScroll = m.bookmarkCursor
	}
	if m.bookmarkCursor >= m.bookmarkScroll+visibleRows {
		m.bookmarkScroll = m.bookmarkCursor - visibleRows + 1
	}
	if m.bookmarkScroll < 0 {
		m.bookmarkScroll = 0
	}
}

// jumpToBookmark dispara um tea.Cmd assíncrono para validar via os.Stat o alvo do
// favorito sem bloquear o loop de interface durante a navegação (RF-ARQ-04, RNF-05).
func (m *Module) jumpToBookmark(bm contracts.FileBookmark) tea.Cmd {
	cleanPath := filepath.Clean(bm.Path)
	return func() tea.Msg {
		info, err := os.Stat(cleanPath)
		if err != nil {
			return bookmarkJumpMsg{
				targetPath: cleanPath,
				err:        sanitizeSingleLine(err.Error()),
			}
		}
		return bookmarkJumpMsg{
			targetPath: cleanPath,
			isDir:      info.IsDir(),
		}
	}
}

// applyBookmarkJump conclui a navegação para o destino do favorito após validação assíncrona em disco (RF-ARQ-04, RF-ARQ-02).
func (m *Module) applyBookmarkJump(msg bookmarkJumpMsg) tea.Cmd {
	if msg.err != "" {
		m.setStatus("Favorito indisponivel: "+msg.err, true)
		return nil
	}

	targetPane := focusLeft
	panePtr := &m.left
	if m.focus == focusRight && m.rightMode == rightModeDir {
		targetPane = focusRight
		panePtr = &m.right
	} else {
		m.focus = focusLeft
	}

	panePtr.reqSeq++
	seq := panePtr.reqSeq
	panePtr.loading = true
	panePtr.err = ""
	panePtr.entries = nil
	panePtr.selected = make(map[string]bool)

	if msg.isDir {
		panePtr.dir = msg.targetPath
		panePtr.cursor = 0
		panePtr.scrollOffset = 0
		m.setStatus("Salto para favorito: "+sanitizeSingleLine(msg.targetPath), false)
		return loadDirCmd(targetPane, msg.targetPath, seq, "")
	}

	parentDir := filepath.Dir(msg.targetPath)
	baseName := filepath.Base(msg.targetPath)
	panePtr.dir = parentDir
	panePtr.cursor = 0
	panePtr.scrollOffset = 0
	m.setStatus("Salto para favorito: "+sanitizeSingleLine(baseName), false)

	cmds := []tea.Cmd{loadDirCmd(targetPane, parentDir, seq, baseName)}
	if m.rightMode == rightModePreview {
		m.preview.scrollOffset = 0
		cmds = append(cmds, m.loadPreviewCmd(msg.targetPath))
	}
	return tea.Batch(cmds...)
}

// renderBookmarksModalBody renderiza a lista de favoritos do modal destacando itens do Cofre Clínico com [LOCK] (RF-ARQ-04, RF-PSI-01, RNF-02).
func (m *Module) renderBookmarksModalBody(contentWidth int) string {
	if contentWidth < 20 {
		contentWidth = 20
	}

	var lines []string
	lines = append(lines, m.styles.TextSecondary.Render(components.Truncate("Favoritos salvos (pressione Enter para abrir no painel ativo):", contentWidth)))
	lines = append(lines, m.styles.BorderMuted.Render(strings.Repeat("-", contentWidth)))

	if len(m.bookmarks) == 0 {
		lines = append(lines, m.styles.TextMuted.Render("  (Nenhum favorito salvo. Use [b] em um arquivo ou diretorio.)"))
	} else {
		maxRows := 8
		m.clampBookmarkCursor(maxRows)
		end := m.bookmarkScroll + maxRows
		if end > len(m.bookmarks) {
			end = len(m.bookmarks)
		}
		for i := m.bookmarkScroll; i < end; i++ {
			bm := m.bookmarks[i]
			prefix := "  "
			if i == m.bookmarkCursor {
				prefix = "> "
			}
			alias := sanitizeSingleLine(bm.Alias)
			if alias == "" {
				alias = sanitizeSingleLine(filepath.Base(bm.Path))
			}
			tagLabel := ""
			if len(bm.Tags) > 0 {
				tagLabel = " [" + sanitizeSingleLine(strings.Join(bm.Tags, ",")) + "]"
			}
			vaultMark := ""
			if isInsideVault(bm.Path, m.cfg.VaultMountPoint) {
				vaultMark = "[LOCK] "
			}
			shortPath := shortenPathForTitle(bm.Path, max(20, contentWidth/2))
			row := fmt.Sprintf("%s%s%s%s -> %s", prefix, vaultMark, alias, tagLabel, shortPath)
			row = components.Truncate(row, contentWidth)
			if i == m.bookmarkCursor {
				lines = append(lines, m.styles.SelectedRow.Render(row))
			} else {
				lines = append(lines, m.styles.TextPrimary.Render(row))
			}
		}
	}

	lines = append(lines, m.styles.BorderMuted.Render(strings.Repeat("-", contentWidth)))
	lines = append(lines, m.styles.TextMuted.Render(components.Truncate("[j/k] Mover  [Enter] Abrir  [d] Remover  [B/Esc] Fechar", contentWidth)))
	return strings.Join(lines, "\n")
}
