package app

import "sync"

type eventSubscription struct {
	id uint64
	fn func(any)
}

// EventBus is a typed, thread-safe in-process publish/subscribe bus for cross-module signals.
//
// Publish snapshots matching subscribers under a read lock and releases the lock before invoking
// handlers synchronously, so callbacks may safely Subscribe, Unsubscribe, or Publish re-entrantly
// without deadlocking. Panics in individual handlers are recovered and isolated from sibling
// subscribers; register an optional panic hook via SetPanicHandler to observe them.
type EventBus struct {
	mu      sync.RWMutex
	nextID  uint64
	subs    map[string][]eventSubscription
	onPanic func(topic string, recovered any)
}

// NewEventBus creates an empty, ready-to-use EventBus.
func NewEventBus() *EventBus {
	return &EventBus{
		subs: make(map[string][]eventSubscription),
	}
}

// SetPanicHandler registers an optional callback invoked when a subscriber panics during Publish.
// Pass nil to clear the handler. The hook runs outside the bus lock.
func (b *EventBus) SetPanicHandler(fn func(topic string, recovered any)) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.onPanic = fn
	b.mu.Unlock()
}

// Subscribe registers a typed handler for topic and returns an idempotent unsubscribe function.
// Messages published with a payload type other than T are safely ignored for this subscriber.
// Passing a nil bus or nil handler returns a no-op unsubscribe function.
func Subscribe[T any](bus *EventBus, topic string, handler func(T)) func() {
	if bus == nil || handler == nil {
		return func() {}
	}
	wrapped := func(payload any) {
		typed, ok := payload.(T)
		if !ok {
			return
		}
		handler(typed)
	}

	bus.mu.Lock()
	if bus.subs == nil {
		bus.subs = make(map[string][]eventSubscription)
	}
	bus.nextID++
	id := bus.nextID
	old := bus.subs[topic]
	// Copy-on-write so Publish can iterate its snapshot safely without holding locks.
	next := make([]eventSubscription, len(old)+1)
	copy(next, old)
	next[len(old)] = eventSubscription{id: id, fn: wrapped}
	bus.subs[topic] = next
	bus.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			bus.unsubscribe(topic, id)
		})
	}
}

func (b *EventBus) unsubscribe(topic string, id uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	old := b.subs[topic]
	idx := -1
	for i, sub := range old {
		if sub.id == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	if len(old) == 1 {
		delete(b.subs, topic)
		return
	}
	// Copy-on-write preserves slices currently being iterated by concurrent Publish calls.
	next := make([]eventSubscription, 0, len(old)-1)
	next = append(next, old[:idx]...)
	next = append(next, old[idx+1:]...)
	b.subs[topic] = next
}

// Publish dispatches payload to all subscribers currently registered for topic.
// Subscribers are invoked outside the bus lock and panics are isolated per subscriber.
// Calling Publish on a nil bus is a safe no-op.
func Publish[T any](bus *EventBus, topic string, payload T) {
	if bus == nil {
		return
	}
	bus.mu.RLock()
	handlers := bus.subs[topic]
	onPanic := bus.onPanic
	bus.mu.RUnlock()

	for _, sub := range handlers {
		invokeEventHandler(topic, sub.fn, payload, onPanic)
	}
}

func invokeEventHandler(topic string, fn func(any), payload any, onPanic func(string, any)) {
	defer func() {
		if r := recover(); r != nil && onPanic != nil {
			onPanic(topic, r)
		}
	}()
	fn(payload)
}
