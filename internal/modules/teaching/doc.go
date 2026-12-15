// Package teaching implementa o módulo de Docência & Planejamento Acadêmico
// (Alt+5) do TUI Workspace, atendendo aos requisitos RF-DOC-01 a RF-DOC-06.
//
// # Funcionalidades Acadêmicas e Fluxos Principais
//
// O módulo organiza-se com uma barra lateral fixa à esquerda e um painel
// principal com 4 sub-abas navegáveis por teclado (1..4, Tab):
//
//   - Hierarquia Acadêmica (RF-DOC-01, hierarchy.go): estrutura a árvore
//     Instituição -> Curso -> Disciplina -> Turma -> Semestre com expansão e
//     recolhimento na barra lateral, resolução automática de contexto efetivo
//     (turma e disciplina ativas) e criação incremental de nós via modal (a).
//   - Planos de Aula e Diário Pós-Aula (RF-DOC-02, RF-DOC-03, plans_diary.go):
//     criação e edição de planos vinculados a datas (Tema, Objetivos,
//     Metodologia, Recursos e Status Planejada/Ministrada/Reagendada) com
//     leitura em Modo Zen de 78 colunas, indexação no SearchRegistry e abertura
//     automática do Diário de Classe ao marcar aula como Ministrada (m) ou ao
//     receber contracts.EvtLessonCompleted via EventBus (RF-CORE-04).
//   - Planilha TUI de Notas e Frequência (RF-DOC-04, grades.go): grade
//     interativa célula a célula (h/j/k/l e setas) com preservação de posição
//     entre OnBlur/OnFocus (inclusive após Captura Rápida Ctrl+Space), cálculo
//     automático de média ponderada, registro de faltas e destaque visual
//     (StateWarn com prefixo '!') para médias abaixo de 6.0.
//   - Repositório de Materiais (RF-DOC-05, materials.go): catalogação de
//     slides, listas e provas por disciplina com caminho e tags, indexados no
//     SearchRegistry global para consulta rápida entre semestres.
//   - Assistente Pedagógico Local via Ollama (RF-DOC-06, ai.go): seleção de
//     modelos instalados (/api/tags, tecla M), geração assíncrona de rascunhos
//     (Plano de Aula, Rubrica ou Questões via AIService.Generate com
//     CallerModule == contracts.ModTeaching) e busca RAG local híbrida
//     (AIService.Embed + pontuação lexical) sobre planos e materiais anteriores.
//
// # Uso Seguro/Degradável de IA e Assincronicidade (tea.Cmd)
//
// Toda persistência no TeachingStore, indexação no SearchRegistry e chamada HTTP
// ao AIService (Ollama em localhost:11434) executa em comandos tea.Cmd assíncronos
// com timeouts delimitados para jamais travar o loop da UI (RNF-05). Quando o
// Ollama está offline ou AIService é nil, o módulo degrada graciosamente (RNF-06):
// a busca RAG opera em modo 100% Fallback Lexical e a geração exibe aviso claro
// mantendo planos, diário, planilha e materiais plenamente funcionais.
//
// # Isolamento Estrito e Compatibilidade TTY
//
// Este pacote não importa outros pacotes de internal/modules/*, comunicando-se
// exclusivamente via internal/contracts, EventBus e internal/ui/components.
// Toda entrada textual e saída renderizada é sanitizada para ASCII,
// Box-Drawing e Block Elements (RNF-01, RNF-02, RNF-03, RNF-04).
package teaching
