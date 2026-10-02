package rig

import (
	"sort"
	"sync"
)

// EventKind classifies bus events. The string value is the "kind" field of
// the WebSocket event frame.
type EventKind string

const (
	EventFreq    EventKind = "freq"
	EventMode    EventKind = "mode"
	EventVFO     EventKind = "vfo"
	EventPTT     EventKind = "ptt"
	EventDCD     EventKind = "squelch"
	EventMeter   EventKind = "meter"
	EventLevel   EventKind = "level"
	EventFunc    EventKind = "func"
	EventSplit   EventKind = "split"
	EventRepeat  EventKind = "repeater"
	EventTone    EventKind = "tone"
	EventMemory  EventKind = "memory"
	EventSat     EventKind = "satellite"
	EventPreset  EventKind = "preset"
	EventCatalog EventKind = "catalog" // stored satellites/repeaters/simplex/settings changed
	EventGeneric EventKind = "state"
)

// Event is one change notification. Only the fields relevant to Kind are
// set. Source is "cat" for changes made through radio-ctl and "radio" for
// changes the operator made on the front panel (transceive broadcasts).
type Event struct {
	Kind   EventKind `json:"kind"`
	VFO    string    `json:"vfo,omitempty"`
	Hz     uint64    `json:"hz,omitempty"`
	Mode   string    `json:"mode,omitempty"`
	Width  int       `json:"width,omitempty"`
	Name   string    `json:"name,omitempty"`
	Value  *float64  `json:"value,omitempty"`
	On     *bool     `json:"on,omitempty"`
	Text   string    `json:"text,omitempty"`
	Source string    `json:"source,omitempty"`
}

func ptrF(v float64) *float64 { return &v }
func ptrB(v bool) *bool       { return &v }

// Handler is invoked for every published event, in registration order, from
// the publishing goroutine. Handlers must not block.
type Handler func(Event)

// Subscription identifies a registered handler.
type Subscription struct {
	bus *Bus
	id  int
}

// Unsubscribe removes the handler; safe to call more than once.
func (s Subscription) Unsubscribe() {
	if s.bus != nil {
		s.bus.mu.Lock()
		delete(s.bus.subs, s.id)
		s.bus.mu.Unlock()
	}
}

// Bus is a synchronous in-process event bus.
type Bus struct {
	mu     sync.Mutex
	nextID int
	subs   map[int]Handler
}

// NewBus returns an empty bus.
func NewBus() *Bus { return &Bus{subs: map[int]Handler{}} }

// Subscribe registers h.
func (b *Bus) Subscribe(h Handler) Subscription {
	b.mu.Lock()
	defer b.mu.Unlock()
	id := b.nextID
	b.nextID++
	b.subs[id] = h
	return Subscription{bus: b, id: id}
}

// Publish delivers e to all handlers in registration order. A panicking
// handler is isolated from the others.
func (b *Bus) Publish(e Event) {
	b.mu.Lock()
	ids := make([]int, 0, len(b.subs))
	for id := range b.subs {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	hs := make([]Handler, 0, len(ids))
	for _, id := range ids {
		hs = append(hs, b.subs[id])
	}
	b.mu.Unlock()
	for _, h := range hs {
		func() {
			defer func() { _ = recover() }()
			h(e)
		}()
	}
}

// HandlerCount returns the number of registered handlers.
func (b *Bus) HandlerCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}
