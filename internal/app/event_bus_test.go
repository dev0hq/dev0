package app

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestEventBusTopicIsolationAndTypeSafety(t *testing.T) {
	bus := NewEventBus()

	var sitesEvents []string
	var serviceEvents []int

	unsubSites := Subscribe(bus, "sites.changed", func(domain string) {
		sitesEvents = append(sitesEvents, domain)
	})
	defer unsubSites()

	unsubServices := Subscribe(bus, "services.port", func(port int) {
		serviceEvents = append(serviceEvents, port)
	})
	defer unsubServices()

	Publish(bus, "sites.changed", "app.test")
	Publish(bus, "services.port", 6379)
	// Mismatched payload type on the same topic must be ignored safely.
	Publish(bus, "sites.changed", 12345)
	Publish(bus, "other.topic", "ignored")

	if len(sitesEvents) != 1 || sitesEvents[0] != "app.test" {
		t.Fatalf("unexpected sites events: %+v", sitesEvents)
	}
	if len(serviceEvents) != 1 || serviceEvents[0] != 6379 {
		t.Fatalf("unexpected service events: %+v", serviceEvents)
	}
}

func TestEventBusUnsubscribeIdempotentAndReentrant(t *testing.T) {
	bus := NewEventBus()

	var firstCount, secondCount int
	var unsubFirst func()
	unsubFirst = Subscribe(bus, "tick", func(n int) {
		firstCount++
		// Re-entrant unsubscribe + nested publish must not deadlock.
		unsubFirst()
		if n == 1 {
			Publish(bus, "nested", "from-handler")
		}
	})

	var nestedGot string
	unsubNested := Subscribe(bus, "nested", func(s string) {
		nestedGot = s
	})
	defer unsubNested()

	unsubSecond := Subscribe(bus, "tick", func(int) {
		secondCount++
	})
	defer unsubSecond()

	Publish(bus, "tick", 1)
	unsubFirst() // idempotent repeat call
	Publish(bus, "tick", 2)

	if firstCount != 1 {
		t.Fatalf("expected first handler once, got %d", firstCount)
	}
	if secondCount != 2 {
		t.Fatalf("expected second handler twice, got %d", secondCount)
	}
	if nestedGot != "from-handler" {
		t.Fatalf("expected nested publish to deliver, got %q", nestedGot)
	}
}

func TestEventBusPanicIsolation(t *testing.T) {
	bus := NewEventBus()

	var panicTopic string
	var panicVal any
	bus.SetPanicHandler(func(topic string, recovered any) {
		panicTopic = topic
		panicVal = recovered
	})

	var survivorCalled bool
	unsubBad := Subscribe(bus, "boom", func(string) {
		panic("subscriber failed")
	})
	defer unsubBad()

	unsubGood := Subscribe(bus, "boom", func(string) {
		survivorCalled = true
	})
	defer unsubGood()

	Publish(bus, "boom", "go")

	if !survivorCalled {
		t.Fatal("expected sibling subscriber to run after panic")
	}
	if panicTopic != "boom" || panicVal != "subscriber failed" {
		t.Fatalf("unexpected panic report: topic=%q val=%v", panicTopic, panicVal)
	}
}

func TestEventBusConcurrentPublishSubscribeUnsubscribe(t *testing.T) {
	bus := NewEventBus()

	var received atomic.Int64
	const workers = 16
	const iterations = 100

	var wg sync.WaitGroup
	wg.Add(workers * 2)

	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				unsub := Subscribe(bus, "load", func(v int) {
					received.Add(int64(v))
				})
				Publish(bus, "load", 1)
				unsub()
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				Publish(bus, "load", 1)
			}
		}()
	}

	wg.Wait()
	if received.Load() == 0 {
		t.Fatal("expected concurrent publishes to deliver events")
	}
}

func TestEventBusNilSafe(t *testing.T) {
	var bus *EventBus
	unsub := Subscribe(bus, "noop", func(string) {})
	unsub()
	Publish(bus, "noop", "value")
	bus.SetPanicHandler(nil)

	live := NewEventBus()
	nilHandlerUnsub := Subscribe[string](live, "noop", nil)
	nilHandlerUnsub()
	Publish(live, "noop", "value")
}
