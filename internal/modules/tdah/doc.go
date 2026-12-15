// Package tdah implementa o módulo de Organização Diária e Suporte ao TDAH (Alt+7)
// do TUI Workspace.
//
// # Responsabilidades e Requisitos Atendidos
//
//   - Fluxo de Captura Rápida universal (RF-TDAH-01): o atalho global Ctrl+Space
//     é tratado pelo núcleo (internal/core/app.go) sobre qualquer aba, persiste o
//     item no TaskStore e publica contracts.EvtQuickCaptureCreated no EventBus.
//     Este módulo assina o evento em fila thread-safe (busMu / pendingCaptures),
//     mescla itens recém-capturados via effectiveInboxTasks() sem perder dados e
//     disponibiliza triagem rápida pela tecla i (modeInboxTriage: promover para
//     Foco [f/Enter], mover para Backlog TODO [t] ou arquivar [x]).
//   - Regra dos 3 Focos Diários (RF-TDAH-02): limita estritamente os focos ativos
//     exibidos a no máximo 3 tarefas prioritárias (maxDailyFocuses = 3), ocultando
//     o restante do backlog para prevenir paralisia decisória. O seletor modal
//     acionado por v (modeFocusPicker) permite promover tarefas de TODO/INBOX ou
//     realizar troca explícita em duas etapas quando os 3 focos já estão ocupados.
//   - Decomposição de tarefas em micro-passos com fallback local/IA (RF-TDAH-03,
//     RNF-06): permite adicionar micro-passos manualmente (tecla a / modeAddSubtask)
//     ou solicitar geração automática de 3 passos concretos (tecla b no painel de
//     focos ou tecla k em tarefas zumbis) via breakdownTaskCmd e generateMicroSteps.
//     Quando contracts.AIService (Ollama local) está disponível, envia o prompt
//     com timeout de 5s e parseia até 3 itens em parseAISteps; quando AIService é
//     nulo, offline ou retorna erro, degrada graciosamente gerando 3 passos
//     determinísticos locais via localMicroSteps.
//   - Timer Pomodoro visual e sonoro (RF-TDAH-04): cronômetro regressivo integrado
//     com ciclos configuráveis (25/5 min padrão ou 50/10 min alternados via c),
//     tick assíncrono de 1s protegido por geração (timerGen), barra de progresso
//     em blocos (components.RenderProgress), sinal sonoro padrão de terminal BEL
//     (\a via bellCmd) na virada entre FOCUS e BREAK e publicação contínua de
//     contracts.EvtPomodoroUpdated para o cabeçalho global.
//   - Modo Túnel / Foco Extremo (RF-TDAH-05): implementa contracts.TunnelCapable
//     (IsTunnelMode, SetTunnelMode, RenderTunnelView) acionado por F11 ou Ctrl+F,
//     ocultando menus, barras e painéis secundários para centralizar apenas a tarefa
//     única em execução e o cronômetro regressivo — funcionando como visão de foco
//     minimalista dedicada equivalente ao ZenView para execução sem distrações.
//   - Rotinas recorrentes, Tarefas Zumbis e Ritual de Encerramento (RF-TDAH-06 a
//     RF-TDAH-08): checklist diário com reset automático na mudança de data
//     (ResetRoutinesIfNewDay), detecção de tarefas adiadas >= 3 vezes
//     (zombieThreshold = 3) com badge [!] para quebra/reativação (k) ou arquivamento
//     sem penalidade (x), e ritual guiado em 3 etapas (r / modeRitual).
//
// # Isolamento Modular, Eventos Cruzados e Assincronicidade
//
// O pacote não importa nenhum outro módulo de internal/modules/*, comunicando-se
// exclusivamente por internal/contracts e EventBus. Além de EvtQuickCaptureCreated e
// EvtPomodoroUpdated, assina EvtHealthEnergyLogged (RF-CORE-04, RF-PSI-05) para
// exibir sugestão de carga leve (1-2 focos) quando energia <= 2 ou sono < 6h.
// Toda operação de banco (TaskStore), indexação (SearchRegistry) e IA (AIService)
// ocorre via tea.Cmd assíncrono (RNF-05), garantindo operação 100% teclado
// (RNF-03), resposta a SIGWINCH (RNF-04) e saída estritamente compatível com
// RNF-01 e RNF-02 via sanitizeRNF02 e fitExactBox.
package tdah
