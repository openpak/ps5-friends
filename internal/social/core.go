package social

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/openpak/ps5-common/accountcore"
)

// CoreBackend is the slice of the OpenPak account core ps5-friends fronts:
// Links + Social + Sessions. *accountcore.Client and *accountcore.Memory both implement it.
type CoreBackend interface {
	accountcore.SocialCore
	accountcore.SessionsCore
}

// DefaultLeaseTTL matches server.PresenceTTL and the account core's 300-second session lease cap.
const DefaultLeaseTTL = 5 * time.Minute

type ps5PresenceMeta struct {
	sessionID    string
	availability string
	platform     string
	titles       []GameTitle
	explicit     bool
	lastSeen     time.Time
	renewedAt    time.Time
}

// CoreStore backs ps5-friends directly by the OpenPak account core (Social for friends, requests,
// blocks and interaction enforcement; Sessions for online/title presence). Zero persistent player
// state is kept in this process; only transient PS5-shaped display fields (gameTitleInfoList,
// platform) and active session IDs are cached for the duration of a presence lease.
type CoreStore struct {
	core     CoreBackend
	log      *slog.Logger
	now      func() time.Time
	leaseTTL time.Duration

	mu   sync.Mutex
	meta map[string]ps5PresenceMeta // core account UUID -> ephemeral PS5 presence overlay
}

var _ Store = (*CoreStore)(nil)

// NewCore builds a core-backed Store.
func NewCore(core CoreBackend, log *slog.Logger) *CoreStore {
	if log == nil {
		log = slog.Default()
	}
	return &CoreStore{
		core:     core,
		log:      log,
		now:      time.Now,
		leaseTTL: DefaultLeaseTTL,
		meta:     map[string]ps5PresenceMeta{},
	}
}

// SetNow overrides the clock (tests).
func (c *CoreStore) SetNow(fn func() time.Time) { c.now = fn }

func (c *CoreStore) resolve(ctx context.Context, id string) (string, error) {
	cid, err := accountcore.ResolveCoreAccount(ctx, c.core, id)
	if err != nil {
		if accountcore.IsNotFound(err) {
			return "", ErrNotFound
		}
		return "", err
	}
	return cid, nil
}

func (c *CoreStore) projectIDs(ctx context.Context, coreIDs []string) ([]string, error) {
	out := make([]string, 0, len(coreIDs))
	for _, cid := range coreIDs {
		psnID, _, err := accountcore.ProjectPSNAccount(ctx, c.core, cid)
		if err != nil {
			return nil, err
		}
		out = append(out, psnID)
	}
	sort.Strings(out)
	return out, nil
}

func (c *CoreStore) Friends(ctx context.Context, id string) ([]string, error) {
	coreID, err := c.resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	fs, err := c.core.ListFriends(ctx, coreID)
	if err != nil {
		return nil, err
	}
	allowed := make([]string, 0, len(fs))
	for _, f := range fs {
		ok, _, err := c.core.CheckInteraction(ctx, coreID, f.AccountID, accountcore.InteractionDiscover)
		if err != nil {
			return nil, err
		}
		if ok {
			allowed = append(allowed, f.AccountID)
		}
	}
	return c.projectIDs(ctx, allowed)
}

func (c *CoreStore) Received(ctx context.Context, id string) ([]string, error) {
	coreID, err := c.resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	reqs, err := c.core.ListIncomingRequests(ctx, coreID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(reqs))
	for _, r := range reqs {
		ids = append(ids, r.AccountID)
	}
	return c.projectIDs(ctx, ids)
}

func (c *CoreStore) Sent(ctx context.Context, id string) ([]string, error) {
	coreID, err := c.resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	reqs, err := c.core.ListOutgoingRequests(ctx, coreID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(reqs))
	for _, r := range reqs {
		ids = append(ids, r.AccountID)
	}
	return c.projectIDs(ctx, ids)
}

func (c *CoreStore) Blocks(ctx context.Context, id string) ([]string, error) {
	coreID, err := c.resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	bs, err := c.core.ListBlocks(ctx, coreID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(bs))
	for _, b := range bs {
		ids = append(ids, b.AccountID)
	}
	return c.projectIDs(ctx, ids)
}

func (c *CoreStore) Relation(ctx context.Context, id, other string) (Relation, error) {
	a, err := c.resolve(ctx, id)
	if err != nil {
		return RelNone, err
	}
	b, err := c.resolve(ctx, other)
	if err != nil {
		if err == ErrNotFound {
			return RelNone, nil
		}
		return RelNone, err
	}
	rel, err := c.core.GetRelationship(ctx, a, b)
	if err != nil {
		return RelNone, err
	}
	switch rel {
	case accountcore.RelFriends:
		return RelFriend, nil
	case accountcore.RelPendingOutgoing:
		return RelRequested, nil
	case accountcore.RelPendingIncoming:
		return RelRequesting, nil
	default:
		return RelNone, nil
	}
}

func (c *CoreStore) IsBlocked(ctx context.Context, a, b string) (bool, error) {
	ac, err := c.resolve(ctx, a)
	if err != nil {
		return false, err
	}
	bc, err := c.resolve(ctx, b)
	if err != nil {
		if err == ErrNotFound {
			return false, nil
		}
		return false, err
	}
	rel, err := c.core.GetRelationship(ctx, ac, bc)
	if err != nil {
		return false, err
	}
	return rel == accountcore.RelBlockedBySelf || rel == accountcore.RelBlockedByOther, nil
}

func (c *CoreStore) Request(ctx context.Context, from, to string) (Outcome, error) {
	if from == to {
		return 0, ErrSelf
	}
	fc, err := c.resolve(ctx, from)
	if err != nil {
		return 0, err
	}
	tc, err := c.resolve(ctx, to)
	if err != nil {
		return 0, err
	}
	if fc == tc {
		return 0, ErrSelf
	}
	rel, err := c.core.GetRelationship(ctx, fc, tc)
	if err != nil {
		return 0, err
	}
	switch rel {
	case accountcore.RelBlockedBySelf, accountcore.RelBlockedByOther:
		return 0, ErrBlocked
	case accountcore.RelFriends:
		return AlreadyFriends, nil
	case accountcore.RelPendingOutgoing:
		return AlreadySent, nil
	case accountcore.RelPendingIncoming:
		if _, err := c.core.AcceptFriend(ctx, fc, tc, ""); err != nil {
			return 0, err
		}
		return Accepted, nil
	}
	st, err := c.core.RequestFriend(ctx, fc, tc, "")
	if err != nil {
		if accountcore.IsFailedPrecondition(err) {
			// Handle race where a reverse request or block arrived concurrently.
			if r2, rerr := c.core.GetRelationship(ctx, fc, tc); rerr == nil {
				switch r2 {
				case accountcore.RelPendingIncoming:
					if _, aerr := c.core.AcceptFriend(ctx, fc, tc, ""); aerr != nil {
						return 0, aerr
					}
					return Accepted, nil
				case accountcore.RelBlockedBySelf, accountcore.RelBlockedByOther:
					return 0, ErrBlocked
				}
			}
			return 0, ErrBlocked
		}
		if accountcore.IsNotFound(err) {
			return 0, ErrNotFound
		}
		if accountcore.IsInvalidArgument(err) {
			return 0, ErrSelf
		}
		return 0, err
	}
	if st == accountcore.FriendStateAccepted {
		return AlreadyFriends, nil
	}
	return Sent, nil
}

func (c *CoreStore) Remove(ctx context.Context, id, other string) error {
	a, err := c.resolve(ctx, id)
	if err != nil {
		return err
	}
	b, err := c.resolve(ctx, other)
	if err != nil {
		if err == ErrNotFound {
			return ErrNothing
		}
		return err
	}
	rel, err := c.core.GetRelationship(ctx, a, b)
	if err != nil {
		return err
	}
	if rel != accountcore.RelFriends && rel != accountcore.RelPendingIncoming && rel != accountcore.RelPendingOutgoing {
		return ErrNothing
	}
	if err := c.core.RemoveFriend(ctx, a, b); err != nil {
		if accountcore.IsPermissionDenied(err) {
			return ErrBlocked
		}
		return err
	}
	return nil
}

func (c *CoreStore) Block(ctx context.Context, id, other string) error {
	if id == other {
		return ErrSelf
	}
	a, err := c.resolve(ctx, id)
	if err != nil {
		return err
	}
	b, err := c.resolve(ctx, other)
	if err != nil {
		return err
	}
	if a == b {
		return ErrSelf
	}
	// PSN semantics: blocking severs any existing friendship or pending request.
	if err := c.core.RemoveFriend(ctx, a, b); err != nil {
		if accountcore.IsPermissionDenied(err) {
			return ErrBlocked
		}
		return err
	}
	if err := c.core.Block(ctx, a, b); err != nil {
		if accountcore.IsPermissionDenied(err) {
			return ErrBlocked
		}
		return err
	}
	return nil
}

func (c *CoreStore) Unblock(ctx context.Context, id, other string) error {
	a, err := c.resolve(ctx, id)
	if err != nil {
		return err
	}
	b, err := c.resolve(ctx, other)
	if err != nil {
		if err == ErrNotFound {
			return ErrNothing
		}
		return err
	}
	rel, err := c.core.GetRelationship(ctx, a, b)
	if err != nil {
		return err
	}
	if rel != accountcore.RelBlockedBySelf {
		return ErrNothing
	}
	return c.core.Unblock(ctx, a, b)
}

func (c *CoreStore) SetPresence(ctx context.Context, id string, p Presence) error {
	coreID, err := c.resolve(ctx, id)
	if err != nil {
		return err
	}
	now := c.now()
	if p.Availability == "unavailable" {
		c.mu.Lock()
		prev := c.meta[coreID]
		sid := prev.sessionID
		c.meta[coreID] = ps5PresenceMeta{
			availability: "unavailable",
			platform:     p.Platform,
			explicit:     true,
			lastSeen:     now,
		}
		c.mu.Unlock()
		if sid != "" {
			if err := c.core.ExpireSession(ctx, sid); err != nil && !accountcore.IsNotFound(err) {
				return err
			}
		}
		return nil
	}

	titleID := ""
	if len(p.Titles) > 0 {
		titleID = p.Titles[0].NpTitleID
	}
	sid, _, err := c.core.RegisterSession(ctx, accountcore.RegisterSessionRequest{
		AccountID:    coreID,
		Namespace:    accountcore.Namespace,
		TitleID:      titleID,
		EndpointRef:  "ps5-friends",
		LeaseSeconds: int32(c.leaseTTL.Seconds()),
		Client:       "ps5",
	})
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.meta[coreID] = ps5PresenceMeta{
		sessionID:    sid,
		availability: p.Availability,
		platform:     p.Platform,
		titles:       append([]GameTitle(nil), p.Titles...),
		explicit:     true,
		lastSeen:     now,
		renewedAt:    now,
	}
	c.mu.Unlock()
	return nil
}

func (c *CoreStore) Touch(ctx context.Context, id string) {
	coreID, err := c.resolve(ctx, id)
	if err != nil {
		return
	}
	now := c.now()
	c.mu.Lock()
	m := c.meta[coreID]
	// Do not override an explicit "unavailable" announcement until the lease window expires.
	if m.explicit && m.availability == "unavailable" && now.Sub(m.lastSeen) <= c.leaseTTL {
		c.mu.Unlock()
		return
	}
	sid := m.sessionID
	renewDue := sid == "" || now.Sub(m.renewedAt) >= c.leaseTTL/2
	titleID := ""
	if len(m.titles) > 0 {
		titleID = m.titles[0].NpTitleID
	}
	c.mu.Unlock()

	if !renewDue {
		c.mu.Lock()
		m = c.meta[coreID]
		m.lastSeen = now
		c.meta[coreID] = m
		c.mu.Unlock()
		return
	}
	if sid != "" {
		if _, err := c.core.Heartbeat(ctx, sid); err == nil {
			c.mu.Lock()
			m = c.meta[coreID]
			m.lastSeen = now
			m.renewedAt = now
			c.meta[coreID] = m
			c.mu.Unlock()
			return
		}
	}
	newSID, _, err := c.core.RegisterSession(ctx, accountcore.RegisterSessionRequest{
		AccountID:    coreID,
		Namespace:    accountcore.Namespace,
		TitleID:      titleID,
		EndpointRef:  "ps5-friends",
		LeaseSeconds: int32(c.leaseTTL.Seconds()),
		Client:       "ps5",
	})
	if err != nil {
		c.log.Warn("presence session register failed", "err", err)
		return
	}
	c.mu.Lock()
	m = c.meta[coreID]
	m.sessionID = newSID
	m.lastSeen = now
	m.renewedAt = now
	c.meta[coreID] = m
	c.mu.Unlock()
}

func platformForNamespace(ns string) string {
	switch strings.ToLower(ns) {
	case "", "ps5":
		return "PS5"
	case "ps4":
		return "ps4"
	case "np", "ps3":
		return "PS3"
	default:
		return strings.ToUpper(ns)
	}
}

func (c *CoreStore) Presence(ctx context.Context, id string) (Presence, bool, error) {
	coreID, err := c.resolve(ctx, id)
	if err != nil {
		if err == ErrNotFound {
			return Presence{}, false, nil
		}
		return Presence{}, false, err
	}
	ps, err := c.core.GetPresence(ctx, []string{coreID})
	if err != nil {
		return Presence{}, false, err
	}
	c.mu.Lock()
	m, hasMeta := c.meta[coreID]
	c.mu.Unlock()

	if len(ps) > 0 {
		// Prefer a live PS5 session when the account is signed in on multiple consoles.
		chosen := ps[0]
		for _, p := range ps[1:] {
			if p.Namespace == accountcore.Namespace {
				chosen = p
				break
			}
		}
		seen := c.now()
		if chosen.SinceUnix > 0 {
			if hasMeta && m.lastSeen.After(time.Unix(chosen.SinceUnix, 0)) {
				seen = m.lastSeen
			} else if !hasMeta {
				seen = time.Unix(chosen.SinceUnix, 0).UTC()
			}
		}
		plat := platformForNamespace(chosen.Namespace)
		out := Presence{
			Availability: "availableToPlay",
			Platform:     plat,
			Set:          true,
			Online:       true,
			LastSeen:     seen,
		}
		if chosen.Namespace == accountcore.Namespace && hasMeta && m.explicit {
			if m.platform != "" {
				out.Platform = m.platform
			}
			if m.availability != "" {
				out.Availability = m.availability
				out.Online = m.availability != "unavailable"
			}
			if len(m.titles) > 0 {
				out.Titles = append([]GameTitle(nil), m.titles...)
			}
		} else if chosen.TitleID != "" {
			out.Titles = []GameTitle{{
				NpTitleID: chosen.TitleID,
				TitleName: chosen.TitleID,
				Format:    plat,
			}}
		}
		return out, true, nil
	}

	// No live session in the account core -> offline.
	if hasMeta && !m.lastSeen.IsZero() {
		return Presence{
			Availability: "unavailable",
			Platform:     m.platform,
			Set:          true,
			Online:       false,
			LastSeen:     m.lastSeen,
		}, true, nil
	}
	return Presence{}, false, nil
}

// Erase drops any transient presence cache entries and expires tracked sessions for ids.
// Durable friendships, requests and blocks live in the account core and are erased there.
func (c *CoreStore) Erase(ctx context.Context, ids []string) (int, error) {
	c.mu.Lock()
	var sids []string
	n := 0
	for _, id := range ids {
		key := strings.ToLower(id)
		if m, ok := c.meta[key]; ok {
			if m.sessionID != "" {
				sids = append(sids, m.sessionID)
			}
			delete(c.meta, key)
			n++
		}
	}
	c.mu.Unlock()
	for _, sid := range sids {
		_ = c.core.ExpireSession(ctx, sid)
	}
	return n, nil
}
