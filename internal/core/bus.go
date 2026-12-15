package core

import (
	"sync"
	"time"

	"tui-workspace/internal/contracts"
)

// Garantia em tempo de compilação de que InMemoryBus satisfaz contracts.EventBus.
var _ contracts.EventBus = (*InMemoryBus)(nil)

// InMemoryBus implementa contracts.EventBus com despacho síncrono e seguro
// para concorrência (RF-CORE-04, RNF-05).
//
// Decisão de projeto: o mapa de assinantes é protegido por sync.RWMutex e os
// handlers são copiados para um slice temporário sob RLock antes da invocação
// fora do lock. Isso permite múltiplas publicações concorrentes sem contenção e
// evita deadlocks caso um handler chame Publish ou Subscribe de forma
// reentrante durante o tratamento de um evento.
type InMemoryBus struct {
	// mu sincroniza leitura e escrita no mapa de assinantes.
	mu sync.RWMutex
	// handlers associa cada EventTopic à lista ordenada de callbacks inscritos.
	handlers map[contracts.EventTopic][]contracts.EventHandler
}

// NewEventBus cria um InMemoryBus pronto para registrar assinantes e publicar
// eventos de domínio entre módulos (RF-CORE-04).
func NewEventBus() *InMemoryBus {
	return &InMemoryBus{
		handlers: make(map[contracts.EventTopic][]contracts.EventHandler),
	}
}

// Subscribe registra handler para receber todos os eventos publicados em topic.
// Chamadas com handler nil são ignoradas silenciosamente para evitar panics no
// despacho. Seguro para invocação concorrente e reentrante.
func (b *InMemoryBus) Subscribe(topic contracts.EventTopic, handler contracts.EventHandler) {
	if handler == nil {
		return
	}
	b.mu.Lock()
	b.handlers[topic] = append(b.handlers[topic], handler)
	b.mu.Unlock()
}

// Publish despacha event para todos os assinantes inscritos em event.Topic.
// Se event.Timestamp estiver zerado, preenche automaticamente com time.Now().
// A cópia do slice sob RLock garante que o lock já esteja liberado quando cada
// handler executar, evitando deadlock em cascatas de eventos (ex.:
// EvtLessonCompleted -> EvtNavigateModule).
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
