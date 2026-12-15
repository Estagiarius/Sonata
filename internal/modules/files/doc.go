// Package files implementa o módulo de gestão de arquivos, pré-visualização e
// monitoramento de discos (Alt+3) do TUI Workspace.
//
// # Responsabilidades e Requisitos Atendidos
//
//   - Navegador Dual-Pane (RF-ARQ-01): dois painéis lado a lado (esquerdo e
//     direito) operáveis 100% por teclado (Tab alterna painéis, Space seleciona
//     múltiplos itens, c/F5 copia, v/F6 move, d/F8 remove com confirmação).
//   - Pré-visualização assíncrona (RF-ARQ-02): renderiza no painel direito
//     arquivos Markdown, código-fonte com realce léxico leve, tabelas CSV
//     alinhadas em ASCII, diretórios, aviso de binários e extração de texto de
//     PDFs via pdftotext (com degradação graciosa se ausente, RNF-06).
//   - Discos e pontos de montagem (RF-ARQ-03): consulta dispositivos de bloco via
//     lsblk -J com fallback automático para /proc/mounts e syscall.Statfs,
//     destacando o cofre clínico com [LOCK ISOLADO] e permitindo montar/desmontar
//     via udisksctl.
//   - Favoritos virtuais (RF-ARQ-04): gerencia atalhos persistidos em
//     BookmarkStore sem modificar o sistema de arquivos subjacente.
//   - Fila de operações em background (RF-ARQ-05): executa cópia, movimentação
//     e remoção passo a passo via tea.Cmd (runFileOpStepCmd), exibindo progresso
//     percentual na barra inferior sem bloquear a navegação (RNF-05).
//
// # Barreira de Privacidade Clínica e Sanitização
//
// Em atendimento a RF-PSI-01 e RF-PSI-06, isInsideVault (incluindo resolução de
// symlinks) impede que arquivos situados em VaultMountPoint (/mnt/cofre_clinico)
// sejam indexados no SearchRegistry global ao criar favoritos. Todo nome de
// arquivo, saída externa (lsblk, udisksctl, pdftotext) e conteúdo exibido passa
// por sanitizeRNF02 / sanitizeSingleLine (sanitize.go) para remover sequências
// ANSI e caracteres fora do padrão RNF-02.
//
// # Isolamento Estrito e Fluxo TEA Assíncrono (tea.Cmd)
//
// Este pacote importa apenas internal/contracts, internal/ui,
// internal/ui/components, Bubble Tea, Lipgloss e biblioteca padrão, sem
// referências a outros módulos de internal/modules/*. Sequenciadores por painel
// (reqSeq), discos (disksReqSeq) e preview (preview.reqSeq) descartam respostas
// assíncronas obsoletas e preservam o estado entre trocas de aba (RF-CORE-01).
package files
