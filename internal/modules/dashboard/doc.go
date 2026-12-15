// Package dashboard implementa o módulo de início (Dashboard, Alt+1) do TUI Workspace.
//
// # Responsabilidades e Requisitos Atendidos
//
// O módulo apresenta uma visão geral em grade 2x2 projetada para reduzir a carga
// cognitiva (RF-CORE-05), reunindo em uma única tela:
//   - AGENDA DE HOJE: compromissos do dia ordenados cronologicamente e carga
//     horária frente ao limite cognitivo diário de 8h (RF-CAL-04).
//   - FOCO ATUAL (TDAH): tarefa em foco, próximo micro-passo acionável e barra
//     de progresso do cronômetro Pomodoro (RF-TDAH-02, RF-TDAH-04).
//   - INBOX RAPIDA: tarefas capturadas aguardando triagem (RF-TDAH-01).
//   - SAUDE & SISTEMA: sparkline de sono dos últimos 7 dias, último nível de
//     energia (RF-PSI-05), uso do disco raiz, estado do Cofre Clínico (RF-PSI-01)
//     e disponibilidade do Ollama local (RNF-06).
//
// # Isolamento Estrito entre Módulos
//
// Em conformidade com a arquitetura modular, este pacote não importa nenhum
// outro pacote de internal/modules/*. Dependências externas restringem-se a
// internal/contracts, internal/ui, internal/ui/components, Bubble Tea, Lipgloss e
// biblioteca padrão. Ao acionar Enter ou Space em um quadrante, o módulo apenas
// publica contracts.EvtNavigateModule no EventBus (RF-CORE-04).
//
// # Fluxo TEA Assíncrono (tea.Cmd) e Degradação Graciosa
//
// Toda leitura de repositórios (TaskStore, CalendarStore, PersonalHealthStore),
// checagem de disco (syscall.Statfs), consulta ao ClinicalVault e sondagem HTTP
// do AIService ocorre de forma assíncrona via tea.Cmd em Init, OnFocus e tecla r
// (RNF-05). Contadores monotônicos (loadSeq, lastDataSeq, lastAISeq) descartam
// respostas fora de ordem. Notificações do EventBus são coalescidas por mutex
// e canal bufferizado (eventSignal) e consumidas por armBusListenerCmd.
//
// # Compatibilidade Visual e Teclado
//
// Toda a navegação é operável exclusivamente por teclado (RNF-03), preserva
// estado em OnBlur/OnFocus (RF-CORE-01), responde a redimensionamentos (RNF-04)
// e sanitiza dados dinâmicos para ASCII, Box-Drawing e Block Elements (RNF-01,
// RNF-02), degradando graciosamente quando serviços ou stores estão ausentes
// (RNF-06).
package dashboard
