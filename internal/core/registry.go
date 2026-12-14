package core

import "tui-workspace/internal/contracts"

// Registry maintains the ordered list of workspace modules in memory across tab switches.
type Registry struct {
	modules   []contracts.WorkspaceModule
	activeIdx int
}

// NewRegistry creates a Registry initialized with the provided ordered modules.
// Nil modules are ignored. If at least one module is present, index 0 is active.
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

// Count returns the total number of registered modules.
func (r *Registry) Count() int {
	return len(r.modules)
}

// ActiveIndex returns the index of the currently active module, or -1 if empty.
func (r *Registry) ActiveIndex() int {
	if len(r.modules) == 0 || r.activeIdx < 0 || r.activeIdx >= len(r.modules) {
		return -1
	}
	return r.activeIdx
}

// Active returns the currently active module, or nil if no modules are registered.
func (r *Registry) Active() contracts.WorkspaceModule {
	idx := r.ActiveIndex()
	if idx < 0 {
		return nil
	}
	return r.modules[idx]
}

// SwitchToIndex switches the active module to idx, returning previous and next modules
// and whether the active module actually changed.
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

// SwitchToID switches the active module to the first module matching id.
func (r *Registry) SwitchToID(id contracts.ModuleID) (prev, next contracts.WorkspaceModule, changed bool) {
	idx := r.IndexByID(id)
	if idx < 0 {
		return nil, nil, false
	}
	return r.SwitchToIndex(idx)
}

// All returns a shallow copy of the ordered module slice.
func (r *Registry) All() []contracts.WorkspaceModule {
	out := make([]contracts.WorkspaceModule, len(r.modules))
	copy(out, r.modules)
	return out
}

// IndexByID returns the 0-based index of the module matching id, or -1 if not found.
func (r *Registry) IndexByID(id contracts.ModuleID) int {
	for i, m := range r.modules {
		if m.ID() == id {
			return i
		}
	}
	return -1
}

// UpdateModule updates the stored module instance at idx in place.
func (r *Registry) UpdateModule(idx int, mod contracts.WorkspaceModule) {
	if mod == nil || idx < 0 || idx >= len(r.modules) {
		return
	}
	r.modules[idx] = mod
}
