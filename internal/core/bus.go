package core

import (
	"sync"
	"time"

	"tui-workspace/internal/contracts"
)

var _ contracts.EventBus = (*InMemoryBus)(nil)

// InMemoryBus is a thread-safe synchronous-dispatch event bus.
// Handlers are copied under RLock and invoked outside the lock so handlers
// can safely publish or subscribe to additional events without deadlocking.
type InMemoryBus struct {
	mu       sync.RWMutex
	handlers map[contracts.EventTopic][]contracts.EventHandler
}

// NewEventBus creates a ready-to-use InMemoryBus.
func NewEventBus() *InMemoryBus {
	return &InMemoryBus{
		handlers: make(map[contracts.EventTopic][]contracts.EventHandler),
	}
}

// Subscribe registers a handler for the given topic.
func (b *InMemoryBus) Subscribe(topic contracts.EventTopic, handler contracts.EventHandler) {
	if handler == nil {
		return
	}
	b.mu.Lock()
	b.handlers[topic] = append(b.handlers[topic], handler)
	b.mu.Unlock()
}

// Publish dispatches an event to all subscribers registered for its topic.
// If Timestamp is zero, it is populated with time.Now().
func (b *InMemoryBus) Publish(event contracts.DomainEvent) {
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}

	b.mu.RLock()
	registered := b.handlers[event.Topic]
	var copied []contracts.EventHandler
	if len(registered) > 0 {
		copied = make([]contracts.EventHandler, len(registered))
		copy(copied, registered)
	}
	b.mu.RUnlock()

	for _, h := range copied {
		if h != nil {
			h(event)
		}
	}
}
