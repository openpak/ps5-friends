package social

import (
	"context"
	"testing"
)

func TestRequestAcceptBlock(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()
	if o, err := m.Request(ctx, "1", "2"); err != nil || o != Sent {
		t.Fatal(o, err)
	}
	if o, err := m.Request(ctx, "1", "2"); err != nil || o != AlreadySent {
		t.Fatal(o, err)
	}
	if o, err := m.Request(ctx, "2", "1"); err != nil || o != Accepted {
		t.Fatal(o, err)
	}
	if rel, err := m.Relation(ctx, "1", "2"); err != nil || rel != RelFriend {
		t.Fatal("not friends", rel, err)
	}
	if err := m.Block(ctx, "1", "2"); err != nil {
		t.Fatal(err)
	}
	if rel, _ := m.Relation(ctx, "2", "1"); rel != RelNone {
		t.Fatal("block did not sever")
	}
	if blk, _ := m.IsBlocked(ctx, "2", "1"); !blk {
		t.Fatal("block not recorded")
	}
}

func TestMemoryEraseRemovesBothSidesOnly(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()
	_, _ = m.Request(ctx, "1", "2")
	_, _ = m.Request(ctx, "2", "1") // friends 1<->2
	_, _ = m.Request(ctx, "3", "1") // request into 1
	_, _ = m.Request(ctx, "1", "4") // request out of 1
	_ = m.Block(ctx, "1", "5")
	_ = m.Block(ctx, "6", "1") // someone else blocked 1
	_, _ = m.Request(ctx, "7", "8")
	_, _ = m.Request(ctx, "8", "7") // unrelated friends
	_ = m.Block(ctx, "7", "9")
	_ = m.SetPresence(ctx, "1", Presence{})
	n, err := m.Erase(ctx, []string{"1"})
	if err != nil || n != 7 { // 2 friend rows + 2 requests + 2 blocks + presence
		t.Fatalf("n=%d err=%v", n, err)
	}
	for _, id := range []string{"2", "3", "4", "5", "6"} {
		f, _ := m.Friends(ctx, id)
		r, _ := m.Received(ctx, id)
		s, _ := m.Sent(ctx, id)
		b, _ := m.Blocks(ctx, id)
		rel, _ := m.Relation(ctx, id, "1")
		blk, _ := m.IsBlocked(ctx, id, "1")
		if len(f)+len(r)+len(s)+len(b) != 0 || rel != RelNone || blk {
			t.Fatalf("%s still references 1", id)
		}
	}
	if rel, _ := m.Relation(ctx, "7", "8"); rel != RelFriend {
		t.Fatal("unrelated accounts touched")
	}
	if bs, _ := m.Blocks(ctx, "7"); len(bs) != 1 {
		t.Fatal("unrelated block touched")
	}
	if n, err := m.Erase(ctx, []string{"1"}); err != nil || n != 0 {
		t.Fatalf("second run n=%d err=%v", n, err)
	}
}
