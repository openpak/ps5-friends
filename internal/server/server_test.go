package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openpak/ps5-common/accountcore"
	"github.com/openpak/ps5-common/oauth"

	"openpak/ps5-friends/internal/social"
)

type env struct {
	t   *testing.T
	h   http.Handler
	sg  *oauth.Signer
	srv *Server
}

func newEnvWithStore(t *testing.T, st social.Store) *env {
	t.Helper()
	sg, err := oauth.NewSigner([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st}
	return &env{t, s.Handler(sg), sg, s}
}

func newEnv(t *testing.T) *env {
	return newEnvWithStore(t, social.NewMemory())
}

func (e *env) do(acct, method, path, body string) *httptest.ResponseRecorder {
	tok, _ := e.sg.Sign(oauth.Claims{AccountID: acct, Expires: time.Now().Add(time.Hour).Unix()})
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

const base = "/api/userProfile/v1/internal/users/"

func (e *env) want(w *httptest.ResponseRecorder, code int, sub string) {
	e.t.Helper()
	if w.Code != code || !strings.Contains(w.Body.String(), sub) {
		e.t.Fatalf("got %d %s, want %d containing %q", w.Code, w.Body.String(), code, sub)
	}
}

func TestRequiresAuth(t *testing.T) {
	e := newEnv(t)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, httptest.NewRequest("GET", base+"me/friends", nil))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}

func TestFriendFlow(t *testing.T) {
	e := newEnv(t)
	e.want(e.do("1", "PUT", base+"me/friends/2", ""), 204, "")
	e.want(e.do("2", "GET", base+"me/friends/receivedRequests", ""), 200, `"friends":["1"]`)
	e.want(e.do("2", "GET", base+"me/friends/requests", ""), 200, `"friends":["1"]`)
	e.want(e.do("1", "GET", base+"me/friends/2/summary", ""), 200, `"requested"`)
	e.want(e.do("1", "GET", base+"me/friends", ""), 200, `"friends":[]`)
	// accept
	e.want(e.do("2", "PUT", base+"me/friends/1", ""), 204, "")
	e.want(e.do("1", "GET", base+"me/friends", ""), 200, `"friends":["2"],"totalItemCount":1`)
	e.want(e.do("2", "GET", base+"1/friends", ""), 200, `"friends":["2"]`)
	e.want(e.do("3", "GET", base+"1/friends", ""), 403, "Not permitted by access control")
	e.want(e.do("2", "GET", base+"me/friends/receivedRequests", ""), 200, `"totalItemCount":0`)
	// someone else's graph is not editable
	e.want(e.do("3", "PUT", base+"1/friends/3", ""), 403, "")
	e.want(e.do("1", "PUT", base+"me/friends/1", ""), 400, "")
	e.want(e.do("1", "DELETE", base+"me/friends/2", ""), 204, "")
	e.want(e.do("1", "DELETE", base+"me/friends/2", ""), 404, "")
	e.want(e.do("2", "GET", base+"me/friends", ""), 200, `"friends":[]`)
}

func TestPaging(t *testing.T) {
	e := newEnv(t)
	for _, o := range []string{"10", "11", "12"} {
		e.do("1", "PUT", base+"me/friends/"+o, "")
		e.do(o, "PUT", base+"me/friends/1", "")
	}
	e.want(e.do("1", "GET", base+"me/friends?limit=2", ""), 200, `"nextOffset":2`)
	e.want(e.do("1", "GET", base+"me/friends?limit=2&offset=2", ""), 200, `"previousOffset":0`)
}

func TestBlock(t *testing.T) {
	e := newEnv(t)
	e.do("1", "PUT", base+"me/friends/2", "")
	e.do("2", "PUT", base+"me/friends/1", "")
	e.want(e.do("1", "PUT", base+"me/blocks/2", ""), 204, "")
	e.want(e.do("1", "GET", base+"me/blocks", ""), 200, `"blockList":["2"]`)
	e.want(e.do("1", "GET", base+"me/friends", ""), 200, `"friends":[]`)
	e.want(e.do("2", "PUT", base+"me/friends/1", ""), 403, "")
	e.want(e.do("1", "DELETE", base+"me/blocks/2", ""), 204, "")
	e.want(e.do("1", "DELETE", base+"me/blocks/2", ""), 404, "")
	e.want(e.do("2", "PUT", base+"me/friends/1", ""), 204, "")
}

func TestPresence(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	e.srv.Now = func() time.Time { return now }
	e.do("1", "PUT", base+"me/friends/2", "")
	e.do("2", "PUT", base+"me/friends/1", "")
	// inferred: 2 used its token just now
	e.want(e.do("1", "GET", base+"2/basicPresences?type=primary", ""), 200, `"availability":"availableToPlay"`)
	// explicit
	e.want(e.do("2", "PUT", base+"me/basicPresences", `{"availability":"availableToPlay","platform":"PS5","gameTitleInfoList":[{"npTitleId":"PPSA00001_00","titleName":"Demo","format":"PS5"}]}`), 204, "")
	e.want(e.do("1", "GET", base+"2/basicPresences", ""), 200, `"npTitleId":"PPSA00001_00"`)
	e.want(e.do("3", "GET", base+"2/basicPresences", ""), 403, "")
	// token idle past the TTL: unavailable
	now = now.Add(PresenceTTL + time.Minute)
	e.srv.Now = func() time.Time { return now }
	w := e.do("1", "GET", base+"2/basicPresences", "")
	e.want(w, 200, `"availability":"unavailable"`)
	e.want(w, 200, `"onlineStatus":"offline"`)
}

func TestCoreBackedHTTPFlowAndErrors(t *testing.T) {
	ctx := context.Background()
	mem := accountcore.NewMemory()
	u1 := "11111111-1111-1111-1111-111111111111"
	u2 := "22222222-2222-2222-2222-222222222222"
	for _, p := range []struct{ u, s, oid string }{{u1, "1001", "Alice"}, {u2, "1002", "Bob"}} {
		l, _ := mem.ReserveLink(ctx, p.u, accountcore.Namespace, p.s, "")
		_, _ = mem.ActivateLink(ctx, l.LinkID, "")
		_ = mem.SetLinkPublicCode(ctx, l.LinkID, p.oid, "")
	}

	e := newEnvWithStore(t, social.NewCore(mem, nil))
	// Core UUID in OAuth token ("me") + PSN decimal id in URL path!
	e.want(e.do(u1, "PUT", base+"me/friends/1002", ""), 204, "")
	e.want(e.do(u2, "GET", base+"me/friends/receivedRequests", ""), 200, `"friends":["1001"]`)
	e.want(e.do(u2, "PUT", base+"me/friends/1001", ""), 204, "")
	e.want(e.do(u1, "GET", base+"me/friends", ""), 200, `"friends":["1002"]`)
	e.want(e.do(u1, "PUT", base+"me/friends/9999", ""), 404, "Resource not found")

	// Core down -> 502 Bad Gateway (never silently empty or open).
	down := newEnvWithStore(t, social.NewCore(accountcore.NotConfigured{}, nil))
	down.want(down.do(u1, "GET", base+"me/friends", ""), 502, "Social service unavailable")
	down.want(down.do(u1, "PUT", base+"me/friends/1002", ""), 502, "Social service unavailable")
	down.want(down.do(u1, "GET", base+"me/basicPresences", ""), 502, "Social service unavailable")
}
