package social

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openpak/ps5-common/accountcore"
)

const (
	uuidA = "11111111-1111-1111-1111-111111111111"
	uuidB = "22222222-2222-2222-2222-222222222222"
	uuidC = "33333333-3333-3333-3333-333333333333"
)

func linkPS5(t *testing.T, mem *accountcore.Memory, coreID, psnID, onlineID string) {
	t.Helper()
	ctx := context.Background()
	l, err := mem.ReserveLink(ctx, coreID, accountcore.Namespace, psnID, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mem.ActivateLink(ctx, l.LinkID, ""); err != nil {
		t.Fatal(err)
	}
	if err := mem.SetLinkPublicCode(ctx, l.LinkID, onlineID, ""); err != nil {
		t.Fatal(err)
	}
}

func TestCoreStoreFriendLifecycleAndRestart(t *testing.T) {
	ctx := context.Background()
	mem := accountcore.NewMemory()
	linkPS5(t, mem, uuidA, "1001", "Alice")
	linkPS5(t, mem, uuidB, "1002", "Bob")
	// uuidC has no PS5 link (cross-platform friend on Switch/Wii U).

	s1 := NewCore(mem, nil)

	// Send request by PSN decimal ids.
	if o, err := s1.Request(ctx, "1001", "1002"); err != nil || o != Sent {
		t.Fatalf("Request: %v %v", o, err)
	}
	if o, err := s1.Request(ctx, "1001", "1002"); err != nil || o != AlreadySent {
		t.Fatalf("repeat Request: %v %v", o, err)
	}
	if rel, err := s1.Relation(ctx, "1001", "1002"); err != nil || rel != RelRequested {
		t.Fatalf("rel: %v %v", rel, err)
	}
	if rec, err := s1.Received(ctx, "1002"); err != nil || len(rec) != 1 || rec[0] != "1001" {
		t.Fatalf("Received: %v %v", rec, err)
	}
	if sent, err := s1.Sent(ctx, "1001"); err != nil || len(sent) != 1 || sent[0] != "1002" {
		t.Fatalf("Sent: %v %v", sent, err)
	}
	// Accept by reverse Request.
	if o, err := s1.Request(ctx, "1002", "1001"); err != nil || o != Accepted {
		t.Fatalf("accept: %v %v", o, err)
	}

	// Add a cross-platform friend (uuidC) directly in the core.
	if _, err := mem.RequestFriend(ctx, uuidA, uuidC, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.AcceptFriend(ctx, uuidC, uuidA, ""); err != nil {
		t.Fatal(err)
	}

	// Simulate process restart: a brand-new CoreStore over the same account core.
	s2 := NewCore(mem, nil)
	fs, err := s2.Friends(ctx, "1001")
	if err != nil || len(fs) != 2 || fs[0] != "1002" || fs[1] != uuidC {
		t.Fatalf("Friends after restart: %v %v", fs, err)
	}
	// Core UUID caller works identically to PSN id caller.
	fs2, err := s2.Friends(ctx, uuidA)
	if err != nil || len(fs2) != 2 {
		t.Fatalf("Friends by UUID: %v %v", fs2, err)
	}

	// Unknown PSN id -> ErrNotFound on Request.
	if _, err := s2.Request(ctx, "1001", "9999"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}

	// Block severs friendship in the core and prevents new requests.
	if err := s2.Block(ctx, "1001", "1002"); err != nil {
		t.Fatalf("Block: %v", err)
	}
	if fs, err := s2.Friends(ctx, "1001"); err != nil || len(fs) != 1 || fs[0] != uuidC {
		t.Fatalf("Friends after block: %v %v", fs, err)
	}
	if bs, err := s2.Blocks(ctx, "1001"); err != nil || len(bs) != 1 || bs[0] != "1002" {
		t.Fatalf("Blocks: %v %v", bs, err)
	}
	if _, err := s2.Request(ctx, "1002", "1001"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("want ErrBlocked, got %v", err)
	}
	if err := s2.Unblock(ctx, "1001", "1002"); err != nil {
		t.Fatalf("Unblock: %v", err)
	}
	if err := s2.Unblock(ctx, "1001", "1002"); !errors.Is(err, ErrNothing) {
		t.Fatalf("second Unblock: %v", err)
	}
	// Remove declines/cancels a pending request, then returns ErrNothing.
	if _, err := s2.Request(ctx, "1002", "1001"); err != nil {
		t.Fatal(err)
	}
	if err := s2.Remove(ctx, "1001", "1002"); err != nil {
		t.Fatalf("decline pending: %v", err)
	}
	if err := s2.Remove(ctx, "1001", "1002"); !errors.Is(err, ErrNothing) {
		t.Fatalf("second Remove: %v", err)
	}
}

func TestCoreStorePresenceAndCrossConsole(t *testing.T) {
	ctx := context.Background()
	mem := accountcore.NewMemory()
	now := time.Unix(1_800_000_000, 0)
	mem.SetNow(func() time.Time { return now })
	linkPS5(t, mem, uuidA, "1001", "Alice")
	linkPS5(t, mem, uuidB, "1002", "Bob")

	s := NewCore(mem, nil)
	s.SetNow(func() time.Time { return now })

	// SetPresence registers a live session in the account core.
	if err := s.SetPresence(ctx, "1001", Presence{
		Availability: "availableToPlay",
		Platform:     "PS5",
		Titles:       []GameTitle{{NpTitleID: "PPSA00001_00", TitleName: "Demo", Format: "PS5"}},
	}); err != nil {
		t.Fatal(err)
	}
	// Even after a restart (fresh CoreStore without local meta), core session still reports online + title.
	s2 := NewCore(mem, nil)
	s2.SetNow(func() time.Time { return now })
	p, ok, err := s2.Presence(ctx, "1001")
	if err != nil || !ok || !p.Online || len(p.Titles) != 1 || p.Titles[0].NpTitleID != "PPSA00001_00" {
		t.Fatalf("presence after restart: %+v ok=%v err=%v", p, ok, err)
	}

	// Cross-console session registered in account core (e.g. Switch) is visible on PS5!
	if _, _, err := mem.RegisterSession(ctx, accountcore.RegisterSessionRequest{
		AccountID: uuidB, Namespace: "switch", TitleID: "0100000000010000", LeaseSeconds: 300,
	}); err != nil {
		t.Fatal(err)
	}
	pb, ok, err := s2.Presence(ctx, "1002")
	if err != nil || !ok || !pb.Online || pb.Platform != "SWITCH" || len(pb.Titles) != 1 || pb.Titles[0].NpTitleID != "0100000000010000" {
		t.Fatalf("cross-console presence: %+v ok=%v err=%v", pb, ok, err)
	}

	// Explicit unavailable expires the session in the core.
	if err := s.SetPresence(ctx, "1001", Presence{Availability: "unavailable"}); err != nil {
		t.Fatal(err)
	}
	if ps, _ := mem.GetPresence(ctx, []string{uuidA}); len(ps) != 0 {
		t.Fatalf("session not expired: %+v", ps)
	}
	p, ok, err = s.Presence(ctx, "1001")
	if err != nil || !ok || p.Online || p.Availability != "unavailable" {
		t.Fatalf("unavailable presence: %+v ok=%v err=%v", p, ok, err)
	}

	// Erase drops ephemeral cache and is idempotent.
	if n, err := s.Erase(ctx, []string{uuidA}); err != nil || n != 1 {
		t.Fatalf("Erase: n=%d err=%v", n, err)
	}
	if n, err := s.Erase(ctx, []string{uuidA}); err != nil || n != 0 {
		t.Fatalf("second Erase: n=%d err=%v", n, err)
	}
}

func TestCoreStorePropagatesCoreErrors(t *testing.T) {
	ctx := context.Background()
	s := NewCore(accountcore.NotConfigured{}, nil)
	if _, err := s.Friends(ctx, uuidA); !errors.Is(err, accountcore.ErrNotConfigured) {
		t.Fatalf("Friends error: %v", err)
	}
	if _, err := s.Request(ctx, uuidA, uuidB); !errors.Is(err, accountcore.ErrNotConfigured) {
		t.Fatalf("Request error: %v", err)
	}
	if _, _, err := s.Presence(ctx, uuidA); !errors.Is(err, accountcore.ErrNotConfigured) {
		t.Fatalf("Presence error: %v", err)
	}
}
