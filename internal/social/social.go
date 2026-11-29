// Package social is the friend graph, block list and presence store behind
// ps5-friends. Store is the seam: CoreStore fronts the OpenPak account core
// (Social + Sessions) in production; Memory serves tests and PS5_DEV_MEMORY=1.
package social

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

// Relation is how the caller stands to another account.
type Relation string

// The relations Summary reports.
const (
	RelNone       Relation = "no"
	RelFriend     Relation = "friend"
	RelRequested  Relation = "requested"  // the caller sent a request
	RelRequesting Relation = "requesting" // the other account sent one
)

// Errors returned by Store.
var (
	ErrSelf     = errors.New("cannot target yourself")
	ErrBlocked  = errors.New("blocked")
	ErrNothing  = errors.New("no such relationship")
	ErrNotFound = errors.New("account not found")
)

// Outcome of Request.
type Outcome int

// Request outcomes.
const (
	Sent Outcome = iota
	Accepted
	AlreadyFriends
	AlreadySent
)

// GameTitle is one entry of a presence's gameTitleInfoList.
type GameTitle struct {
	NpTitleID      string `json:"npTitleId"`
	TitleName      string `json:"titleName"`
	Format         string `json:"format,omitempty"`
	LaunchPlatform string `json:"launchPlatform,omitempty"`
	NpTitleIconURL string `json:"npTitleIconUrl,omitempty"`
	ConceptIconURL string `json:"conceptIconUrl,omitempty"`
}

// Presence is what an account last announced or what the core reports.
type Presence struct {
	Availability string // availableToPlay or unavailable
	Platform     string // PS5 or ps4
	Titles       []GameTitle
	Set          bool // announced explicitly (PUT) or resolved from core session
	Online       bool // true while a live session exists (or within TTL in Memory)
	LastSeen     time.Time
}

// Store is the storage seam. All ids are PSN account id strings (or core UUIDs).
type Store interface {
	Friends(ctx context.Context, id string) ([]string, error)  // sorted
	Received(ctx context.Context, id string) ([]string, error) // incoming requests, sorted
	Sent(ctx context.Context, id string) ([]string, error)     // outgoing requests, sorted
	Blocks(ctx context.Context, id string) ([]string, error)   // sorted
	Relation(ctx context.Context, id, other string) (Relation, error)
	IsBlocked(ctx context.Context, a, b string) (bool, error)               // either direction
	Request(ctx context.Context, from, to string) (Outcome, error)          // send, or accept an incoming request
	Remove(ctx context.Context, id, other string) error                     // unfriend, cancel or decline
	Block(ctx context.Context, id, other string) error                      // also severs friendship and requests
	Unblock(ctx context.Context, id, other string) error
	SetPresence(ctx context.Context, id string, p Presence) error
	Touch(ctx context.Context, id string) // token seen now
	Presence(ctx context.Context, id string) (Presence, bool, error)
	// Erase drops any local state held for ids and reports the entries removed. Idempotent.
	Erase(ctx context.Context, ids []string) (int, error)
}

type pair struct{ a, b string }

// Memory is the in-memory Store for unit tests and PS5_DEV_MEMORY=1. Safe for concurrent use.
type Memory struct {
	mu      sync.Mutex
	friends map[pair]bool // both orders stored
	reqs    map[pair]bool // from -> to
	blocks  map[pair]bool // blocker -> blocked
	pres    map[string]Presence
	now     func() time.Time
}

// NewMemory returns an empty store.
func NewMemory() *Memory {
	return &Memory{friends: map[pair]bool{}, reqs: map[pair]bool{}, blocks: map[pair]bool{}, pres: map[string]Presence{}, now: time.Now}
}

func list(m map[pair]bool, pick func(pair) (string, bool)) []string {
	out := []string{}
	for k := range m {
		if s, ok := pick(k); ok {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func (m *Memory) Friends(_ context.Context, id string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return list(m.friends, func(k pair) (string, bool) { return k.b, k.a == id }), nil
}

func (m *Memory) Received(_ context.Context, id string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return list(m.reqs, func(k pair) (string, bool) { return k.a, k.b == id }), nil
}

func (m *Memory) Sent(_ context.Context, id string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return list(m.reqs, func(k pair) (string, bool) { return k.b, k.a == id }), nil
}

func (m *Memory) Blocks(_ context.Context, id string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return list(m.blocks, func(k pair) (string, bool) { return k.b, k.a == id }), nil
}

func (m *Memory) Relation(_ context.Context, id, other string) (Relation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.friends[pair{id, other}]:
		return RelFriend, nil
	case m.reqs[pair{id, other}]:
		return RelRequested, nil
	case m.reqs[pair{other, id}]:
		return RelRequesting, nil
	}
	return RelNone, nil
}

func (m *Memory) IsBlocked(_ context.Context, a, b string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.blocks[pair{a, b}] || m.blocks[pair{b, a}], nil
}

func (m *Memory) Request(_ context.Context, from, to string) (Outcome, error) {
	if from == to {
		return 0, ErrSelf
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.blocks[pair{from, to}] || m.blocks[pair{to, from}] {
		return 0, ErrBlocked
	}
	if m.friends[pair{from, to}] {
		return AlreadyFriends, nil
	}
	if m.reqs[pair{to, from}] {
		delete(m.reqs, pair{to, from})
		m.friends[pair{from, to}] = true
		m.friends[pair{to, from}] = true
		return Accepted, nil
	}
	if m.reqs[pair{from, to}] {
		return AlreadySent, nil
	}
	m.reqs[pair{from, to}] = true
	return Sent, nil
}

func (m *Memory) sever(a, b string) bool {
	any := m.friends[pair{a, b}] || m.reqs[pair{a, b}] || m.reqs[pair{b, a}]
	delete(m.friends, pair{a, b})
	delete(m.friends, pair{b, a})
	delete(m.reqs, pair{a, b})
	delete(m.reqs, pair{b, a})
	return any
}

func (m *Memory) Remove(_ context.Context, id, other string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.sever(id, other) {
		return ErrNothing
	}
	return nil
}

func (m *Memory) Block(_ context.Context, id, other string) error {
	if id == other {
		return ErrSelf
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sever(id, other)
	m.blocks[pair{id, other}] = true
	return nil
}

func (m *Memory) Unblock(_ context.Context, id, other string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.blocks[pair{id, other}] {
		return ErrNothing
	}
	delete(m.blocks, pair{id, other})
	return nil
}

func (m *Memory) SetPresence(_ context.Context, id string, p Presence) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p.Set = true
	p.Online = p.Availability != "unavailable"
	p.LastSeen = m.now()
	m.pres[id] = p
	return nil
}

func (m *Memory) Touch(_ context.Context, id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.pres[id]
	p.Online = !p.Set || p.Availability != "unavailable"
	p.LastSeen = m.now()
	m.pres[id] = p
}

func (m *Memory) Presence(_ context.Context, id string) (Presence, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.pres[id]
	return p, ok, nil
}

// Erase implements Store.
func (m *Memory) Erase(_ context.Context, ids []string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	n := 0
	for _, g := range []map[pair]bool{m.friends, m.reqs, m.blocks} {
		for k := range g {
			if set[k.a] || set[k.b] {
				delete(g, k)
				n++
			}
		}
	}
	for _, id := range ids {
		if _, ok := m.pres[id]; ok {
			delete(m.pres, id)
			n++
		}
	}
	return n, nil
}
