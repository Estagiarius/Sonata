// Package core implementa o núcleo de orquestração da TUI: o modelo raiz do
// Bubble Tea (App), o registro ordenado de módulos (Registry), o mapa global
// de atalhos (keymap) e o barramento de eventos em memória (InMemoryBus).
//
// # Arquitetura TEA e preservação de estado (RF-CORE-01, RNF-04)
//
// O Registry mantém todas as instâncias de contracts.WorkspaceModule vivas em
// memória durante toda a sessão. Ao alternar entre abas via Alt+1..7, Esc+1..7,
// F9/F10 ou eventos EvtNavigateModule, o núcleo preserva cursor, filtros,
// rolagem e entradas inacabadas de cada módulo, disparando apenas os hooks
// OnBlur e OnFocus. O modelo raiz App propaga redimensionamentos (SIGWINCH via
// tea.WindowSizeMsg) e mensagens assíncronas em segundo plano para todos os
// módulos registrados, garantindo que operações iniciadas continuem funcionando
// mesmo após trocar de aba (RNF-04, RNF-05).
//
// # Barramento de eventos thread-safe (RF-CORE-04, RNF-05)
//
// InMemoryBus implementa contracts.EventBus usando sync.RWMutex. Ao publicar um
// evento, o slice de handlers é copiado sob RLock e invocado fora do lock,
// permitindo que handlers publiquem ou assinem novos eventos de forma
// reentrante sem risco de deadlock ou data race.
//
// # Atalhos globais e compatibilidade TTY/SSH (RNF-01, RNF-03, RNF-07)
//
//   - Alt+1..7 (e Esc seguido de 1..7 em terminais legados): troca direta entre
//     os 7 módulos do workspace.
//   - F9 / F10: navegação cíclica entre abas, alternativa essencial para TTYs
//     Linux e multiplexadores (tmux/screen) onde Alt+número possa ser interceptado.
//   - Ctrl+Space (ctrl+@ / ctrl+space): abre a Captura Rápida TDAH sobre
//     qualquer tela, interpreta #tags e @hoje e devolve o foco imediatamente ao
//     módulo ativo ao confirmar (RF-TDAH-01).
//   - Ctrl+K: abre a Paleta de Comandos e Busca Global (RF-CORE-02).
//   - F11 / Ctrl+F: alterna o Modo Túnel livre de distrações (RF-TDAH-05).
//   - ?: exibe a Ajuda Global, respeitando contracts.InputCaptureChecker para
//     não engolir '?' durante digitação em formulários.
//   - Ctrl+C / Ctrl+Q: encerra a aplicação de forma limpa.
//
// # Dependências permitidas
//
// Este pacote consome apenas internal/contracts, internal/ui,
// internal/ui/components, Bubble Tea e Lipgloss; não importa módulos de domínio
// (internal/modules/*) nem pacotes concretos de infraestrutura.
package core
