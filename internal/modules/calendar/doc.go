// Package calendar implementa o módulo de calendário e gestão de tempo (Alt+2)
// do TUI Workspace.
//
// # Responsabilidades e Requisitos Atendidos
//
//   - Visualizações múltiplas em ASCII (RF-CAL-01): alternância entre modo
//     Diário (timeline com faixas livres e painel de detalhes), Semanal (grade
//     em 7 colunas) e Mensal (grade compacta com painel lateral do dia).
//   - Codificação semântica por contexto (RF-CAL-02): todo evento pertence a um
//     domínio normalizado (PSI, DOC, DEV, TDAH ou PESSOAL), com badge e estilo
//     semântico vindos de internal/ui.
//   - Time-blocking e margem de transição (RF-CAL-03): detecta trocas adjacentes
//     entre contextos distintos e permite inserir margem de descompressão
//     (IsTransitionBuffer, padrão 15 minutos) com a tecla t.
//   - Conflitos e sobrecarga cognitiva (RF-CAL-04): calcula horas alocadas no
//     dia excluindo margens de transição, sinaliza sobrecarga com state_warn
//     quando excede o teto configurado (padrão 8h) e marca sobreposições.
//   - Interoperabilidade iCalendar (RF-CAL-05): parser e exportador RFC 5545
//     (.ics) com folding/unfolding de 75 octetos, escape de texto, suporte a
//     TZID/DURATION, isolamento de subcomponentes aninhados (VALARM) e
//     deduplicação por UID na importação.
//   - Integração cruzada (RF-CORE-03, RF-CORE-04): exibe vínculos do LinkGraph,
//     assina EvtTaskScheduled para recarregar eventos agendados em outros módulos
//     e publica EvtLessonCompleted ao concluir aulas [DOC] com a tecla x.
//
// # Isolamento Estrito e Fluxo TEA Assíncrono (tea.Cmd)
//
// O pacote não importa outros módulos de internal/modules/*, comunicando-se
// exclusivamente por internal/contracts e EventBus. Operações de persistência
// (CalendarStore), leitura de vínculos (LinkGraph) e E/S de arquivos .ics são
// executadas via tea.Cmd assíncronos (RNF-05) com degradação graciosa em
// memória quando stores opcionais são nulos (RNF-06).
//
// # Timeline, Sanitização e Ergonomia
//
// A timeline diária (timeline.go) intercala eventos e lacunas livres de 08h às
// 20h, evitando travamentos no loop de renderização (views.go) e garantindo
// operação 100% teclado (RNF-03), resposta a SIGWINCH (RNF-04) e conformidade
// estrita com RNF-01 e RNF-02 via sanitizeRNF02.
package calendar
