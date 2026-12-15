package httpcache

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// sharedTestServer answers with the Cache-Control and Vary headers of the cc and
// vary query strings, sets a cookie when cookie is present, and counts its hits
func sharedTestServer(hits *int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(hits, 1)
		q := r.URL.Query()
		if cc := q.Get("cc"); cc != "" {
			w.Header().Set("Cache-Control", cc)
		}
		if vary := q.Get("vary"); vary != "" {
			w.Header().Set("Vary", vary)
		}
		if q.Has("cookie") {
			w.Header().Set("Set-Cookie", "session=first")
		}
		w.Write([]byte("ok"))
	}))
}

func doSharedTestRequest(t *testing.T, client *http.Client, url string, h http.Header) *http.Response {
	t.Helper()
	return doSharedTestMethod(t, client, http.MethodGet, url, h)
}

func doSharedTestMethod(t *testing.T, client *http.Client, method, url string, h http.Header) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	for k, vs := range h {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp
}

func TestTransport_sharedRules(t *testing.T) {
	for _, tc := range []struct {
		name          string
		query         string
		first, second http.Header
		cachedPrivate bool
		cachedShared  bool
	}{
		{name: "public max-age", query: "cc=max-age%3D60", cachedPrivate: true, cachedShared: true},
		{name: "private", query: "cc=private"},
		{name: "private max-age", query: "cc=private,max-age%3D60", cachedPrivate: true},
		{name: "s-maxage greater than max-age", query: "cc=max-age%3D0,s-maxage%3D60", cachedShared: true},
		{name: "s-maxage equal to max-age", query: "cc=max-age%3D60,s-maxage%3D60", cachedPrivate: true, cachedShared: true},
		{name: "s-maxage zero", query: "cc=max-age%3D60,s-maxage%3D0", cachedPrivate: true},
		{
			name: "authorization", query: "cc=max-age%3D60",
			first:  http.Header{"Authorization": {"Bearer a"}},
			second: http.Header{"Authorization": {"Bearer b"}}, cachedPrivate: true,
		},
		{
			name: "authorization public", query: "cc=public,max-age%3D60",
			first:  http.Header{"Authorization": {"Bearer a"}},
			second: http.Header{"Authorization": {"Bearer b"}}, cachedPrivate: true, cachedShared: true,
		},
		{
			name: "authorization s-maxage", query: "cc=s-maxage%3D60",
			first:  http.Header{"Authorization": {"Bearer a"}},
			second: http.Header{"Authorization": {"Bearer b"}}, cachedShared: true,
		},
		{
			name: "authorization must-revalidate", query: "cc=must-revalidate,max-age%3D60",
			first:  http.Header{"Authorization": {"Bearer a"}},
			second: http.Header{"Authorization": {"Bearer b"}}, cachedPrivate: true, cachedShared: true,
		},
		{
			name: "cookie", query: "cc=max-age%3D60",
			first:  http.Header{"Cookie": {"session=a"}},
			second: http.Header{"Cookie": {"session=b"}}, cachedPrivate: true,
		},
		{
			name: "cookie public", query: "cc=public,max-age%3D60",
			first:  http.Header{"Cookie": {"session=a"}},
			second: http.Header{"Cookie": {"session=b"}}, cachedPrivate: true, cachedShared: true,
		},
		{name: "vary star", query: "cc=max-age%3D60&vary=*"},
		{
			name: "vary repeated lines, different", query: "cc=max-age%3D60&vary=X-Tier",
			first:  http.Header{"X-Tier": {"gold", "silver"}},
			second: http.Header{"X-Tier": {"gold", "bronze"}},
		},
		{
			name: "vary repeated lines, same", query: "cc=max-age%3D60&vary=X-Tier",
			first:  http.Header{"X-Tier": {"gold", "silver"}},
			second: http.Header{"X-Tier": {"gold", "silver"}}, cachedPrivate: true, cachedShared: true,
		},
		{
			name: "vary comma joined line, different", query: "cc=max-age%3D60&vary=X-Tier",
			first:  http.Header{"X-Tier": {"gold, silver"}},
			second: http.Header{"X-Tier": {"gold, bronze"}},
		},
		{
			name: "vary comma joined line, same", query: "cc=max-age%3D60&vary=X-Tier",
			first:  http.Header{"X-Tier": {"gold, silver"}},
			second: http.Header{"X-Tier": {"gold, silver"}}, cachedPrivate: true, cachedShared: true,
		},
		{
			name: "vary header absent", query: "cc=max-age%3D60&vary=X-Tier",
			cachedPrivate: true, cachedShared: true,
		},
		{
			name: "vary header empty and absent", query: "cc=max-age%3D60&vary=X-Tier",
			first: http.Header{"X-Tier": {""}}, cachedPrivate: true, cachedShared: true,
		},
	} {
		for _, shared := range []bool{false, true} {
			want := tc.cachedPrivate
			if shared {
				want = tc.cachedShared
			}
			var hits int32
			server := sharedTestServer(&hits)
			tp := NewMemoryCacheTransport()
			tp.Shared = shared
			client := &http.Client{Transport: tp}

			doSharedTestRequest(t, client, server.URL+"/?"+tc.query, tc.first)
			resp := doSharedTestRequest(t, client, server.URL+"/?"+tc.query, tc.second)
			server.Close()

			if have := resp.Header.Get(XFromCache) == "1"; have != want {
				t.Errorf("%s (shared: %v): served from cache: have %v, want %v", tc.name, shared, have, want)
			}
			if wantHits := map[bool]int32{true: 1, false: 2}[want]; atomic.LoadInt32(&hits) != wantHits {
				t.Errorf("%s (shared: %v): backend hits: have %d, want %d", tc.name, shared, atomic.LoadInt32(&hits), wantHits)
			}
		}
	}
}

func TestTransport_sharedSetCookie(t *testing.T) {
	for _, tc := range []struct {
		method string
		shared bool
		want   string
	}{
		{method: http.MethodGet, shared: false, want: "session=first"},
		{method: http.MethodGet, shared: true, want: ""},
		{method: http.MethodHead, shared: false, want: "session=first"},
		{method: http.MethodHead, shared: true, want: ""},
	} {
		var hits int32
		server := sharedTestServer(&hits)
		tp := NewMemoryCacheTransport()
		tp.Shared = tc.shared
		client := &http.Client{Transport: tp}

		url := server.URL + "/?cc=max-age%3D60&cookie"
		first := doSharedTestMethod(t, client, tc.method, url, nil)
		second := doSharedTestMethod(t, client, tc.method, url, nil)
		server.Close()

		if have := first.Header.Get("Set-Cookie"); have != "session=first" {
			t.Errorf("%s shared: %v: first response Set-Cookie: have %q, want %q", tc.method, tc.shared, have, "session=first")
		}
		if have := atomic.LoadInt32(&hits); second.Header.Get(XFromCache) != "1" || have != 1 {
			t.Errorf("%s shared: %v: second response not served from cache (backend hits: %d)", tc.method, tc.shared, have)
		}
		if have := second.Header.Get("Set-Cookie"); have != tc.want {
			t.Errorf("%s shared: %v: cached response Set-Cookie: have %q, want %q", tc.method, tc.shared, have, tc.want)
		}
	}
}
