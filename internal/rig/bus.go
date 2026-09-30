package rig

import "sync"

// EventKind classifies the events published on the bus.
type EventKind int

const (
	// EventStateChanged: a cached state field changed (set or radio-pushed).
	EventStateChanged EventKind = iota
	// EventPTT: PTT keying state changed.
	EventPTT
	// EventDCD: data-carrier-detect state changed.
	EventDCD
	// EventMeter: a meter reading is available.
	EventMeter
)

// Event is one typed bus event. Only the fields relevant to Kind are set.
type Event struct {
	Kind  EventKind `json:"kind"`
	Field string    `json:"field,omitempty"` // StateChanged: which field ("freq", "mode", ...).
	VFO   VFO       `json:"vfo,omitempty"`   // StateChanged: the VFO the change applies to.
	On    bool      `json:"on,omitempty"`    // PTT / DCD: new state.
	Name  string    `json:"name,omitempty"`  // Meter: meter name.
	Val   int       `json:"val,omitempty"`   // Meter: reading.
}

// StateChanged builds a cache-change event for field on vfo.
func StateChanged(field string, vfo VFO) Event {
	return Event{Kind: EventStateChanged, Field: field, VFO: vfo}
}

// PTTEvent builds a PTT state event.
func PTTEvent(on bool) Event { return Event{Kind: EventPTT, On: on} }

// DCDEvent builds a DCD state event.
func DCDEvent(on bool) Event { return Event{Kind: EventDCD, On: on} }

// MeterEvent builds a meter reading event.
func MeterEvent(name string, val int) Event {
	return Event{Kind: EventMeter, Name: name, Val: val}
}

// Handler is invoked for every published event, in registration order, from
// the publishing goroutine (synchronous dispatch).
type Handler func(Event)

// Subscription identifies a registered handler and can be revoked.
type Subscription struct {
	bus *Bus
	id  int
}

// Unsubscribe removes the handler; safe to call more than once.
func (s *Subscription) Unsubscribe() { s.bus.unsubscribe(s.id) }

// Bus is a deterministic in-process event bus: handlers are called
// synchronously, in registration order, from the publisher's goroutine.
// This keeps test sequencing trivial and avoids delivery races.
type Bus struct {
	mu     sync.Mutex
	nextID int
	subs   map[int]Handler
}

// NewBus returns an empty event bus.
func NewBus() *Bus {
	return &Bus{subs: make(map[int]Handler)}
}

// Subscribe registers h and returns its subscription. Registration order is
// preserved for dispatch (insertion order of the id sequence).
func (b *Bus) Subscribe(h Handler) Subscription {
	b.mu.Lock()
	defer b.mu.Unlock()
	id := b.nextID
	b.nextID++
	b.subs[id] = h
	return Subscription{bus: b, id: id}
}

func (b *Bus) unsubscribe(id int) {
	b.mu.Lock()
	delete(b.subs, id)
	b.mu.Unlock()
}

// Publish delivers e to all current handlers in registration order. A handler
// panic does not stop the remaining handlers (it is recovered and re-raised
// after dispatch completes).
func (b *Bus) Publish(e Event) {
	b.mu.Lock()
	type pair struct {
		id int
		h  Handler
	}
	list := make([]pair, 0, len(b.subs))
	for id, h := range b.subs {
		list = append(list, pair{id, h})
	}
	b.mu.Unlock()

	// Sort by id to guarantee registration order (map iteration is random).
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j-1].id > list[j].id; j-- {
			list[j-1], list[j] = list[j], list[j-1]
		}
	}

	var panicked func()
	for _, p := range list {
		func() {
			defer func() {
				if r := recover(); r != nil && panicked == nil {
					panicked = func() { panic(r) }
				}
			}()
			p.h(e)
		}()
	}
	if panicked != nil {
		panicked()
	}
}

// HandlerCount returns the number of registered handlers (test helper).
func (b *Bus) HandlerCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}
