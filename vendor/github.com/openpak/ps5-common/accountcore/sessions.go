package accountcore

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// RegisterSessionRequest mirrors openpak.account.v1.RegisterSessionRequest.
type RegisterSessionRequest struct {
	AccountID    string
	Namespace    string
	TitleID      string
	EndpointRef  string
	LeaseSeconds int32 // optional; server default 30, cap 300
	Client       string
	OS           string
}

// Presence mirrors openpak.account.v1.Presence.
type Presence struct {
	AccountID string
	Namespace string
	TitleID   string
	SinceUnix int64
	NodeID    string
	Client    string
	OS        string
}

// SessionsCore is the account core's live-session and presence contract.
type SessionsCore interface {
	RegisterSession(ctx context.Context, req RegisterSessionRequest) (sessionID string, leaseSeconds int32, err error)
	Heartbeat(ctx context.Context, sessionID string) (leaseSeconds int32, err error)
	ExpireSession(ctx context.Context, sessionID string) error
	GetPresence(ctx context.Context, accountIDs []string) ([]Presence, error)
}

var _ SessionsCore = (*Client)(nil)
var _ SessionsCore = (*Memory)(nil)
var _ SessionsCore = NotConfigured{}

// --- Client (gRPC over HTTP/2) ---

func (c *Client) RegisterSession(ctx context.Context, r RegisterSessionRequest) (string, int32, error) {
	var req pb
	req.str(1, r.AccountID)
	req.str(2, r.Namespace)
	req.str(3, r.TitleID)
	req.str(4, r.EndpointRef)
	if r.LeaseSeconds > 0 {
		req.varint(5, uint64(r.LeaseSeconds))
	}
	req.str(6, r.Client)
	req.str(7, r.OS)
	resp, err := c.call(ctx, sessionsService+"RegisterSession", req)
	if err != nil {
		return "", 0, err
	}
	f := parseFields(resp)
	return f.str(1), int32(f.num(2)), nil
}

func (c *Client) Heartbeat(ctx context.Context, sessionID string) (int32, error) {
	var req pb
	req.str(1, sessionID)
	resp, err := c.call(ctx, sessionsService+"Heartbeat", req)
	if err != nil {
		return 0, err
	}
	return int32(parseFields(resp).num(1)), nil
}

func (c *Client) ExpireSession(ctx context.Context, sessionID string) error {
	var req pb
	req.str(1, sessionID)
	_, err := c.call(ctx, sessionsService+"ExpireSession", req)
	return err
}

func (c *Client) GetPresence(ctx context.Context, accountIDs []string) ([]Presence, error) {
	if len(accountIDs) == 0 {
		return []Presence{}, nil
	}
	var out []Presence
	for start := 0; start < len(accountIDs); start += 200 {
		end := min(start+200, len(accountIDs))
		var req pb
		for _, id := range accountIDs[start:end] {
			req.str(1, id)
		}
		resp, err := c.call(ctx, sessionsService+"GetPresence", req)
		if err != nil {
			return nil, err
		}
		for _, raw := range parseRepeatedBytes(resp, 1) {
			f := parseFields(raw)
			out = append(out, Presence{
				AccountID: f.str(1),
				Namespace: f.str(2),
				TitleID:   f.str(3),
				SinceUnix: int64(f.num(4)),
				NodeID:    f.str(5),
				Client:    f.str(6),
				OS:        f.str(7),
			})
		}
	}
	return out, nil
}

// --- NotConfigured ---

func (NotConfigured) RegisterSession(context.Context, RegisterSessionRequest) (string, int32, error) {
	return "", 0, ErrNotConfigured
}
func (NotConfigured) Heartbeat(context.Context, string) (int32, error) { return 0, ErrNotConfigured }
func (NotConfigured) ExpireSession(context.Context, string) error      { return ErrNotConfigured }
func (NotConfigured) GetPresence(context.Context, []string) ([]Presence, error) {
	return nil, ErrNotConfigured
}

// --- Memory ---

func (m *Memory) ensureSessions() {
	if m.sessions == nil {
		m.sessions = map[string]*memSession{}
	}
}

func (m *Memory) RegisterSession(_ context.Context, req RegisterSessionRequest) (string, int32, error) {
	if req.AccountID == "" || req.Namespace == "" {
		return "", 0, &Error{Code: CodeInvalidArgument, Message: "sessions: invalid request"}
	}
	lease := req.LeaseSeconds
	if lease <= 0 {
		lease = 30
	}
	if lease > 300 {
		lease = 300
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSessions()
	now := m.clock()
	// Replace any existing session for the same (account, namespace) so one PS5 account has one live lease.
	for id, s := range m.sessions {
		if s.accountID == req.AccountID && s.namespace == req.Namespace {
			delete(m.sessions, id)
		}
	}
	m.nextSessN++
	id := fmt.Sprintf("S%d", m.nextSessN)
	m.sessions[id] = &memSession{
		id:        id,
		accountID: req.AccountID,
		namespace: req.Namespace,
		titleID:   req.TitleID,
		endpoint:  req.EndpointRef,
		client:    req.Client,
		os:        req.OS,
		since:     now,
		expires:   now.Add(time.Duration(lease) * time.Second),
	}
	return id, lease, nil
}

func (m *Memory) Heartbeat(_ context.Context, sessionID string) (int32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSessions()
	s, ok := m.sessions[sessionID]
	now := m.clock()
	if !ok || now.After(s.expires) {
		delete(m.sessions, sessionID)
		return 0, notFound()
	}
	s.expires = now.Add(300 * time.Second)
	return 300, nil
}

func (m *Memory) ExpireSession(_ context.Context, sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSessions()
	delete(m.sessions, sessionID)
	return nil
}

func (m *Memory) GetPresence(_ context.Context, accountIDs []string) ([]Presence, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSessions()
	now := m.clock()
	want := make(map[string]bool, len(accountIDs))
	for _, id := range accountIDs {
		want[id] = true
	}
	var out []Presence
	for id, s := range m.sessions {
		if now.After(s.expires) {
			delete(m.sessions, id)
			continue
		}
		if want[s.accountID] {
			out = append(out, Presence{
				AccountID: s.accountID,
				Namespace: s.namespace,
				TitleID:   s.titleID,
				SinceUnix: s.since.Unix(),
				NodeID:    "home",
				Client:    s.client,
				OS:        s.os,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountID < out[j].AccountID })
	return out, nil
}
