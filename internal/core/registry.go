package core

import "tui-workspace/internal/contracts"

// Registry mantém a lista ordenada dos módulos do workspace sempre viva em
// memória durante toda a execução, garantindo alternância instantânea de abas
// sem perda de estado de rolagem, filtros ou edição (RF-CORE-01).
type Registry struct {
	// modules guarda os módulos registrados na ordem das abas (1..N).
	modules []contracts.WorkspaceModule
	// activeIdx armazena o índice base-0 do módulo atualmente focado (-1 se vazio).
	activeIdx int
}

// NewRegistry cria um Registry inicializado com a sequência ordenada de
// módulos informada. Entradas nil são descartadas; havendo ao menos um módulo,
// o índice 0 inicia ativo (normalmente ModDashboard em Alt+1, RF-CORE-05).
func NewRegistry(modules ...contracts.WorkspaceModule) *Registry {
	list := make([]contracts.WorkspaceModule, 0, len(modules))
	for _, m := range modules {
		if m != nil {
			list = append(list, m)
		}
	}
	activeIdx := -1
	if len(list) > 0 {
		activeIdx = 0
	}
	return &Registry{
		modules:   list,
		activeIdx: activeIdx,
	}
}

// Count retorna a quantidade total de módulos registrados.
func (r *Registry) Count() int {
	return len(r.modules)
}

// ActiveIndex retorna o índice base-0 do módulo ativo no momento, ou -1 se o
// registro estiver vazio ou fora dos limites.
func (r *Registry) ActiveIndex() int {
	if len(r.modules) == 0 || r.activeIdx < 0 || r.activeIdx >= len(r.modules) {
		return -1
	}
	return r.activeIdx
}

// Active retorna a instância do módulo atualmente ativo, ou nil se não houver
// módulos registrados.
func (r *Registry) Active() contracts.WorkspaceModule {
	idx := r.ActiveIndex()
	if idx < 0 {
		return nil
	}
	return r.modules[idx]
}

// SwitchToIndex altera o módulo ativo para idx, devolvendo o módulo anterior,
// o novo módulo e um booleano indicando se houve troca efetiva (RF-CORE-01).
// Quando idx é inválido retorna (nil, nil, false); quando já está ativo retorna
// changed=false para evitar reexecutar OnBlur/OnFocus desnecessariamente.
func (r *Registry) SwitchToIndex(idx int) (prev, next contracts.WorkspaceModule, changed bool) {
	if idx < 0 || idx >= len(r.modules) {
		return nil, nil, false
	}
	cur := r.Active()
	if idx == r.activeIdx && cur != nil {
		return cur, cur, false
	}
	r.activeIdx = idx
	return cur, r.modules[idx], true
}

// SwitchToID ativa o primeiro módulo cujo ID corresponda ao identificador
// informado, usado por navegações programáticas como EvtNavigateModule e pela
// Paleta de Comandos (RF-CORE-01, RF-CORE-02, RF-CORE-04).
func (r *Registry) SwitchToID(id contracts.ModuleID) (prev, next contracts.WorkspaceModule, changed bool) {
	idx := r.IndexByID(id)
	if idx < 0 {
		return nil, nil, false
	}
	return r.SwitchToIndex(idx)
}

// All devolve uma cópia rasa da fatia ordenada de módulos para evitar mutação
// acidental da lista interna durante iterações em App.Update.
func (r *Registry) All() []contracts.WorkspaceModule {
	out := make([]contracts.WorkspaceModule, len(r.modules))
	copy(out, r.modules)
	return out
}

// IndexByID busca o índice base-0 do módulo correspondente a id, ou retorna -1
// caso não esteja registrado.
func (r *Registry) IndexByID(id contracts.ModuleID) int {
	for i, m := range r.modules {
		if m.ID() == id {
			return i
		}
	}
	return -1
}

// UpdateModule substitui in-place a instância do módulo no índice idx após uma
// transição de estado Update no ciclo TEA. Entradas nil ou índices inválidos são
// ignorados com segurança.
func (r *Registry) UpdateModule(idx int, mod contracts.WorkspaceModule) {
	if mod == nil || idx < 0 || idx >= len(r.modules) {
		return
	}
	r.modules[idx] = mod
}
