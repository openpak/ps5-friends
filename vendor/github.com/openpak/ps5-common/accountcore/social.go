package accountcore

import (
	"context"
	"sort"
)

// FriendState mirrors openpak.account.v1.FriendState.
type FriendState int

const (
	FriendStateUnspecified FriendState = 0
	FriendStatePending     FriendState = 1
	FriendStateAccepted    FriendState = 2
)

// Relationship mirrors openpak.account.v1.Relationship.
type Relationship int

const (
	RelUnspecified     Relationship = 0
	RelNone            Relationship = 1
	RelPendingIncoming Relationship = 2
	RelPendingOutgoing Relationship = 3
	RelFriends         Relationship = 4
	RelBlockedBySelf   Relationship = 5
	RelBlockedByOther  Relationship = 6
)

// InteractionKind mirrors openpak.account.v1.InteractionKind.
type InteractionKind int

const (
	InteractionUnspecified InteractionKind = 0
	InteractionDiscover    InteractionKind = 1
	InteractionInvite      InteractionKind = 2
	InteractionMessage     InteractionKind = 3
)

// DenialReason mirrors openpak.account.v1.DenialReason.
type DenialReason int

const (
	DenialUnspecified     DenialReason = 0
	DenialAllowed         DenialReason = 1
	DenialBlocked         DenialReason = 2
	DenialNotFriends      DenialReason = 3
	DenialAccountInactive DenialReason = 4
	DenialSelf            DenialReason = 5
)

// Friend mirrors openpak.account.v1.Friend.
type Friend struct {
	AccountID        string
	DisplayName      string
	LastSeenUnix     int64
	FriendsSinceUnix int64
}

// BlockedAccount mirrors openpak.account.v1.BlockedAccount.
type BlockedAccount struct {
	AccountID     string
	DisplayName   string
	BlockedAtUnix int64
}

// SocialCore is the account core's canonical Links + Social contract.
type SocialCore interface {
	Core
	RequestFriend(ctx context.Context, requesterID, addresseeID, idemKey string) (FriendState, error)
	AcceptFriend(ctx context.Context, addresseeID, requesterID, idemKey string) (FriendState, error)
	RemoveFriend(ctx context.Context, accountID, otherID string) error
	ListFriends(ctx context.Context, accountID string) ([]Friend, error)
	ListIncomingRequests(ctx context.Context, accountID string) ([]Friend, error)
	ListOutgoingRequests(ctx context.Context, accountID string) ([]Friend, error)
	GetRelationship(ctx context.Context, accountID, otherID string) (Relationship, error)
	CheckInteraction(ctx context.Context, actorID, targetID string, kind InteractionKind) (bool, DenialReason, error)
	Block(ctx context.Context, blockerID, blockedID string) error
	Unblock(ctx context.Context, blockerID, blockedID string) error
	ListBlocks(ctx context.Context, accountID string) ([]BlockedAccount, error)
}

var _ SocialCore = (*Client)(nil)
var _ SocialCore = (*Memory)(nil)
var _ SocialCore = NotConfigured{}

// --- Client (gRPC over HTTP/2) ---

func (c *Client) RequestFriend(ctx context.Context, requesterID, addresseeID, idemKey string) (FriendState, error) {
	var req pb
	req.str(1, requesterID)
	req.str(2, addresseeID)
	req.str(3, idemKey)
	resp, err := c.call(ctx, socialService+"RequestFriend", req)
	if err != nil {
		return 0, err
	}
	return FriendState(parseFields(resp).num(2)), nil
}

func (c *Client) AcceptFriend(ctx context.Context, addresseeID, requesterID, idemKey string) (FriendState, error) {
	var req pb
	req.str(1, addresseeID)
	req.str(2, requesterID)
	req.str(3, idemKey)
	resp, err := c.call(ctx, socialService+"AcceptFriend", req)
	if err != nil {
		return 0, err
	}
	return FriendState(parseFields(resp).num(1)), nil
}

func (c *Client) RemoveFriend(ctx context.Context, accountID, otherID string) error {
	var req pb
	req.str(1, accountID)
	req.str(2, otherID)
	_, err := c.call(ctx, socialService+"RemoveFriend", req)
	return err
}

func parseFriendList(resp []byte) []Friend {
	raw := parseRepeatedBytes(resp, 1)
	out := make([]Friend, 0, len(raw))
	for _, item := range raw {
		f := parseFields(item)
		out = append(out, Friend{
			AccountID:        f.str(1),
			DisplayName:      f.str(2),
			LastSeenUnix:     int64(f.num(3)),
			FriendsSinceUnix: int64(f.num(4)),
		})
	}
	return out
}

func (c *Client) ListFriends(ctx context.Context, accountID string) ([]Friend, error) {
	var req pb
	req.str(1, accountID)
	resp, err := c.call(ctx, socialService+"ListFriends", req)
	if err != nil {
		return nil, err
	}
	return parseFriendList(resp), nil
}

func (c *Client) ListIncomingRequests(ctx context.Context, accountID string) ([]Friend, error) {
	var req pb
	req.str(1, accountID)
	resp, err := c.call(ctx, socialService+"ListIncomingRequests", req)
	if err != nil {
		return nil, err
	}
	return parseFriendList(resp), nil
}

func (c *Client) ListOutgoingRequests(ctx context.Context, accountID string) ([]Friend, error) {
	var req pb
	req.str(1, accountID)
	resp, err := c.call(ctx, socialService+"ListOutgoingRequests", req)
	if err != nil {
		return nil, err
	}
	return parseFriendList(resp), nil
}

func (c *Client) GetRelationship(ctx context.Context, accountID, otherID string) (Relationship, error) {
	var req pb
	req.str(1, accountID)
	req.str(2, otherID)
	resp, err := c.call(ctx, socialService+"GetRelationship", req)
	if err != nil {
		return RelUnspecified, err
	}
	return Relationship(parseFields(resp).num(1)), nil
}

func (c *Client) CheckInteraction(ctx context.Context, actorID, targetID string, kind InteractionKind) (bool, DenialReason, error) {
	var req pb
	req.str(1, actorID)
	req.str(2, targetID)
	req.varint(3, uint64(kind))
	resp, err := c.call(ctx, socialService+"CheckInteraction", req)
	if err != nil {
		return false, DenialUnspecified, err
	}
	f := parseFields(resp)
	return f.num(1) != 0, DenialReason(f.num(2)), nil
}

func (c *Client) Block(ctx context.Context, blockerID, blockedID string) error {
	var req pb
	req.str(1, blockerID)
	req.str(2, blockedID)
	_, err := c.call(ctx, socialService+"Block", req)
	return err
}

func (c *Client) Unblock(ctx context.Context, blockerID, blockedID string) error {
	var req pb
	req.str(1, blockerID)
	req.str(2, blockedID)
	_, err := c.call(ctx, socialService+"Unblock", req)
	return err
}

func (c *Client) ListBlocks(ctx context.Context, accountID string) ([]BlockedAccount, error) {
	var req pb
	req.str(1, accountID)
	resp, err := c.call(ctx, socialService+"ListBlocks", req)
	if err != nil {
		return nil, err
	}
	raw := parseRepeatedBytes(resp, 1)
	out := make([]BlockedAccount, 0, len(raw))
	for _, item := range raw {
		f := parseFields(item)
		out = append(out, BlockedAccount{
			AccountID:     f.str(1),
			DisplayName:   f.str(2),
			BlockedAtUnix: int64(f.num(3)),
		})
	}
	return out, nil
}

// --- NotConfigured ---

func (NotConfigured) RequestFriend(context.Context, string, string, string) (FriendState, error) {
	return 0, ErrNotConfigured
}
func (NotConfigured) AcceptFriend(context.Context, string, string, string) (FriendState, error) {
	return 0, ErrNotConfigured
}
func (NotConfigured) RemoveFriend(context.Context, string, string) error { return ErrNotConfigured }
func (NotConfigured) ListFriends(context.Context, string) ([]Friend, error) {
	return nil, ErrNotConfigured
}
func (NotConfigured) ListIncomingRequests(context.Context, string) ([]Friend, error) {
	return nil, ErrNotConfigured
}
func (NotConfigured) ListOutgoingRequests(context.Context, string) ([]Friend, error) {
	return nil, ErrNotConfigured
}
func (NotConfigured) GetRelationship(context.Context, string, string) (Relationship, error) {
	return RelUnspecified, ErrNotConfigured
}
func (NotConfigured) CheckInteraction(context.Context, string, string, InteractionKind) (bool, DenialReason, error) {
	return false, DenialUnspecified, ErrNotConfigured
}
func (NotConfigured) Block(context.Context, string, string) error   { return ErrNotConfigured }
func (NotConfigured) Unblock(context.Context, string, string) error { return ErrNotConfigured }
func (NotConfigured) ListBlocks(context.Context, string) ([]BlockedAccount, error) {
	return nil, ErrNotConfigured
}

// --- Memory (matches account core's Social semantics) ---

func (m *Memory) ensureSocialMaps() {
	if m.friends == nil {
		m.friends = map[memPair]int64{}
	}
	if m.reqs == nil {
		m.reqs = map[memPair]int64{}
	}
	if m.blocks == nil {
		m.blocks = map[memPair]int64{}
	}
}

func (m *Memory) RequestFriend(_ context.Context, requesterID, addresseeID, _ string) (FriendState, error) {
	if requesterID == "" || addresseeID == "" {
		return 0, &Error{Code: CodeInvalidArgument, Message: "social: invalid request"}
	}
	if requesterID == addresseeID {
		return 0, &Error{Code: CodeInvalidArgument, Message: "social: self-interaction not permitted"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSocialMaps()
	if _, ok := m.blocks[memPair{requesterID, addresseeID}]; ok {
		return 0, &Error{Code: CodeFailedPrecond, Message: "social: blocked"}
	}
	if _, ok := m.blocks[memPair{addresseeID, requesterID}]; ok {
		return 0, &Error{Code: CodeFailedPrecond, Message: "social: blocked"}
	}
	if _, ok := m.friends[memPair{requesterID, addresseeID}]; ok {
		return FriendStateAccepted, nil
	}
	if _, ok := m.reqs[memPair{requesterID, addresseeID}]; ok {
		return FriendStatePending, nil
	}
	if _, ok := m.reqs[memPair{addresseeID, requesterID}]; ok {
		return 0, &Error{Code: CodeFailedPrecond, Message: "social: addressee already requested"}
	}
	m.reqs[memPair{requesterID, addresseeID}] = m.clock().Unix()
	return FriendStatePending, nil
}

func (m *Memory) AcceptFriend(_ context.Context, addresseeID, requesterID, _ string) (FriendState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSocialMaps()
	if _, ok := m.friends[memPair{addresseeID, requesterID}]; ok {
		return FriendStateAccepted, nil
	}
	if _, ok := m.reqs[memPair{requesterID, addresseeID}]; !ok {
		return 0, &Error{Code: CodeNotFound, Message: "social: not found"}
	}
	delete(m.reqs, memPair{requesterID, addresseeID})
	now := m.clock().Unix()
	m.friends[memPair{addresseeID, requesterID}] = now
	m.friends[memPair{requesterID, addresseeID}] = now
	return FriendStateAccepted, nil
}

func (m *Memory) RemoveFriend(_ context.Context, accountID, otherID string) error {
	if accountID == "" || otherID == "" {
		return &Error{Code: CodeInvalidArgument, Message: "social: invalid request"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSocialMaps()
	delete(m.friends, memPair{accountID, otherID})
	delete(m.friends, memPair{otherID, accountID})
	delete(m.reqs, memPair{accountID, otherID})
	delete(m.reqs, memPair{otherID, accountID})
	return nil
}

func (m *Memory) ListFriends(_ context.Context, accountID string) ([]Friend, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSocialMaps()
	var out []Friend
	for k, since := range m.friends {
		if k.a == accountID {
			out = append(out, Friend{AccountID: k.b, FriendsSinceUnix: since})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountID < out[j].AccountID })
	return out, nil
}

func (m *Memory) ListIncomingRequests(_ context.Context, accountID string) ([]Friend, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSocialMaps()
	var out []Friend
	for k := range m.reqs {
		if k.b == accountID {
			out = append(out, Friend{AccountID: k.a})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountID < out[j].AccountID })
	return out, nil
}

func (m *Memory) ListOutgoingRequests(_ context.Context, accountID string) ([]Friend, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSocialMaps()
	var out []Friend
	for k := range m.reqs {
		if k.a == accountID {
			out = append(out, Friend{AccountID: k.b})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountID < out[j].AccountID })
	return out, nil
}

func (m *Memory) GetRelationship(_ context.Context, accountID, otherID string) (Relationship, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSocialMaps()
	if _, ok := m.blocks[memPair{accountID, otherID}]; ok {
		return RelBlockedBySelf, nil
	}
	if _, ok := m.blocks[memPair{otherID, accountID}]; ok {
		return RelBlockedByOther, nil
	}
	if _, ok := m.friends[memPair{accountID, otherID}]; ok {
		return RelFriends, nil
	}
	if _, ok := m.reqs[memPair{accountID, otherID}]; ok {
		return RelPendingOutgoing, nil
	}
	if _, ok := m.reqs[memPair{otherID, accountID}]; ok {
		return RelPendingIncoming, nil
	}
	return RelNone, nil
}

func (m *Memory) CheckInteraction(_ context.Context, actorID, targetID string, kind InteractionKind) (bool, DenialReason, error) {
	if actorID == "" || targetID == "" || kind == InteractionUnspecified {
		return false, DenialUnspecified, &Error{Code: CodeInvalidArgument, Message: "social: invalid request"}
	}
	if actorID == targetID {
		return false, DenialSelf, &Error{Code: CodeInvalidArgument, Message: "social: self-interaction not permitted"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSocialMaps()
	if _, ok := m.blocks[memPair{actorID, targetID}]; ok {
		return false, DenialBlocked, nil
	}
	if _, ok := m.blocks[memPair{targetID, actorID}]; ok {
		return false, DenialBlocked, nil
	}
	if _, ok := m.friends[memPair{actorID, targetID}]; !ok {
		return false, DenialNotFriends, nil
	}
	return true, DenialAllowed, nil
}

func (m *Memory) Block(_ context.Context, blockerID, blockedID string) error {
	if blockerID == "" || blockedID == "" {
		return &Error{Code: CodeInvalidArgument, Message: "social: invalid request"}
	}
	if blockerID == blockedID {
		return &Error{Code: CodeInvalidArgument, Message: "social: self-interaction not permitted"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSocialMaps()
	if _, exists := m.blocks[memPair{blockerID, blockedID}]; !exists {
		m.blocks[memPair{blockerID, blockedID}] = m.clock().Unix()
	}
	return nil
}

func (m *Memory) Unblock(_ context.Context, blockerID, blockedID string) error {
	if blockerID == "" || blockedID == "" {
		return &Error{Code: CodeInvalidArgument, Message: "social: invalid request"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSocialMaps()
	delete(m.blocks, memPair{blockerID, blockedID})
	return nil
}

func (m *Memory) ListBlocks(_ context.Context, accountID string) ([]BlockedAccount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSocialMaps()
	var out []BlockedAccount
	for k, at := range m.blocks {
		if k.a == accountID {
			out = append(out, BlockedAccount{AccountID: k.b, BlockedAtUnix: at})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountID < out[j].AccountID })
	return out, nil
}
