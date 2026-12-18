package httpcache

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// sharedTestServer answers with the Cache-Control and Vary headers of the cc and
// vary query strings (and a second Cache-Control line with cc2), sets a cookie when cookie
// is present, answers 500 after the first request when fail is present, sends an ETag and
// answers 304 to it when etag is present, and counts its hits
func sharedTestServer(hits *int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(hits, 1)
		q := r.URL.Query()
		if q.Has("fail") && n > 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if cc := q.Get("cc"); cc != "" {
			w.Header().Set("Cache-Control", cc)
		}
		if cc2 := q.Get("cc2"); cc2 != "" {
			w.Header().Add("Cache-Control", cc2)
		}
		if q.Has("etag") {
			w.Header().Set("ETag", `"v1"`)
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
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
		{name: "private in a second line", query: "cc=max-age%3D60&cc2=private", cachedPrivate: true},
		{name: "private in upper case", query: "cc=PRIVATE,max-age%3D60", cachedPrivate: true},
		{
			name: "authorization with s-maxage and private in a second line", query: "cc=s-maxage%3D60&cc2=private",
			first:  http.Header{"Authorization": {"Bearer a"}},
			second: http.Header{"Authorization": {"Bearer b"}},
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
			name: "vary repeated lines and comma joined line", query: "cc=max-age%3D60&vary=X-Tier",
			first:  http.Header{"X-Tier": {"gold", "silver"}},
			second: http.Header{"X-Tier": {"gold, silver"}}, cachedPrivate: true, cachedShared: true,
		},
		{
			name: "vary values with and without spaces", query: "cc=max-age%3D60&vary=X-Tier",
			first:  http.Header{"X-Tier": {"gold,silver"}},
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

func TestGetFreshness_staleRequestDirectives(t *testing.T) {
	defer func() { clock = &realClock{} }()
	for _, respCC := range []string{"s-maxage=1", "max-age=1, must-revalidate", "max-age=1, proxy-revalidate", "max-age=1"} {
		for _, reqCC := range []string{"max-stale", "max-stale=3600", "only-if-cached", "max-age=3600"} {
			for _, shared := range []bool{false, true} {
				// a request max-age never makes a stale response fresh, and must-revalidate
				// applies to every cache while proxy-revalidate and s-maxage only to a shared
				// one (a private cache ignores s-maxage, so its lifetime is zero there)
				want := fresh
				switch {
				case reqCC == "max-age=3600":
					want = stale
				case respCC == "max-age=1, must-revalidate":
					want = stale
				case shared && respCC != "max-age=1":
					want = stale
				}

				respHeaders := http.Header{}
				respHeaders.Set("Date", time.Now().Format(time.RFC1123))
				respHeaders.Set("Cache-Control", respCC)
				reqHeaders := http.Header{}
				reqHeaders.Set("Cache-Control", reqCC)
				clock = &fakeClock{elapsed: 10 * time.Second}

				if have := getFreshness(respHeaders, reqHeaders, shared); have != want {
					t.Errorf("response %q, request %q, shared: %v: have freshness %d, want %d", respCC, reqCC, shared, have, want)
				}
			}
		}
	}
}

func TestGetFreshness_requestMaxAgeShortensRevalidated(t *testing.T) {
	defer func() { clock = &realClock{} }()
	respHeaders := http.Header{}
	respHeaders.Set("Date", time.Now().Format(time.RFC1123))
	respHeaders.Set("Cache-Control", "s-maxage=60")
	reqHeaders := http.Header{}
	reqHeaders.Set("Cache-Control", "max-age=5")
	clock = &fakeClock{elapsed: 10 * time.Second}

	if have := getFreshness(respHeaders, reqHeaders, true); have != stale {
		t.Errorf("have freshness %d, want %d", have, stale)
	}
}

func TestTransport_staleIfError(t *testing.T) {
	defer func() { clock = &realClock{} }()
	for _, tc := range []struct {
		name          string
		query         string
		first, second http.Header
		cachedPrivate bool
		cachedShared  bool
	}{
		{name: "max-age", query: "cc=max-age%3D1,stale-if-error&fail", cachedPrivate: true, cachedShared: true},
		{name: "s-maxage", query: "cc=s-maxage%3D1,stale-if-error&fail", cachedPrivate: true},
		{name: "must-revalidate", query: "cc=max-age%3D1,must-revalidate,stale-if-error&fail"},
		{name: "proxy-revalidate", query: "cc=max-age%3D1,proxy-revalidate,stale-if-error&fail", cachedPrivate: true},
		{
			name: "another vary variant", query: "cc=max-age%3D1,stale-if-error&vary=X-User&fail",
			first:  http.Header{"X-User": {"a"}},
			second: http.Header{"X-User": {"b"}},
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

			clock = &realClock{}
			doSharedTestRequest(t, client, server.URL+"/?"+tc.query, tc.first)
			clock = &fakeClock{elapsed: 10 * time.Second}
			resp := doSharedTestRequest(t, client, server.URL+"/?"+tc.query, tc.second)
			server.Close()

			if have := resp.StatusCode == http.StatusOK; have != want {
				t.Errorf("%s (shared: %v): served the stale response: have %v, want %v (status %d)", tc.name, shared, have, want, resp.StatusCode)
			}
		}
	}
}

// TestTransport_notModifiedNotStored checks that a 304 to a conditional request sent by the
// client, with nothing stored, is not stored and served to the next requests.
func TestTransport_notModifiedNotStored(t *testing.T) {
	for _, shared := range []bool{false, true} {
		var hits int32
		server := sharedTestServer(&hits)
		tp := NewMemoryCacheTransport()
		tp.Shared = shared
		client := &http.Client{Transport: tp}

		url := server.URL + "/?cc=max-age%3D60&etag"
		resp := doSharedTestRequest(t, client, url, http.Header{"If-None-Match": {`"v1"`}})
		if resp.StatusCode != http.StatusNotModified {
			t.Errorf("shared: %v: have status %d, want %d", shared, resp.StatusCode, http.StatusNotModified)
		}
		resp = doSharedTestRequest(t, client, url, nil)
		server.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("shared: %v: have status %d for a request without validators, want %d", shared, resp.StatusCode, http.StatusOK)
		}
	}
}

func TestTransport_onlyIfCachedMustRevalidate(t *testing.T) {
	defer func() { clock = &realClock{} }()
	var hits int32
	server := sharedTestServer(&hits)
	defer server.Close()
	tp := NewMemoryCacheTransport()
	tp.Shared = true
	client := &http.Client{Transport: tp}

	clock = &realClock{}
	doSharedTestRequest(t, client, server.URL+"/?cc=s-maxage%3D1", nil)
	clock = &fakeClock{elapsed: 10 * time.Second}
	resp := doSharedTestRequest(t, client, server.URL+"/?cc=s-maxage%3D1", http.Header{"Cache-Control": {"only-if-cached"}})
	if resp.StatusCode != http.StatusGatewayTimeout {
		t.Errorf("have status %d, want %d", resp.StatusCode, http.StatusGatewayTimeout)
	}
	if have := atomic.LoadInt32(&hits); have != 1 {
		t.Errorf("backend hits: have %d, want 1", have)
	}
}

func TestParseCacheControl_repeatedDirective(t *testing.T) {
	for _, lines := range [][]string{{"max-age=10, max-age=3600"}, {"max-age=10", "MAX-AGE=3600"}} {
		h := http.Header{"Cache-Control": lines}
		if have := parseCacheControl(h)["max-age"]; have != "10" {
			t.Errorf("%q: have max-age %q, want %q", lines, have, "10")
		}
	}
}

// TestTransport_notModifiedAnotherVariant checks that a 304 to a request that does not match
// the Vary of the cached response is passed through, instead of replaced with that response.
func TestTransport_notModifiedAnotherVariant(t *testing.T) {
	for _, shared := range []bool{false, true} {
		var hits int32
		server := sharedTestServer(&hits)
		tp := NewMemoryCacheTransport()
		tp.Shared = shared
		client := &http.Client{Transport: tp}

		url := server.URL + "/?cc=max-age%3D0&vary=X-User&etag"
		doSharedTestRequest(t, client, url, http.Header{"X-User": {"a"}})
		resp := doSharedTestRequest(t, client, url, http.Header{"X-User": {"b"}, "If-None-Match": {`"v1"`}})
		if resp.StatusCode != http.StatusNotModified {
			t.Errorf("shared: %v: have status %d, want %d", shared, resp.StatusCode, http.StatusNotModified)
		}
		// the 304 is not stored in place of the cached response
		resp = doSharedTestRequest(t, client, url, http.Header{"X-User": {"a"}})
		server.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("shared: %v: have status %d after the 304, want %d", shared, resp.StatusCode, http.StatusOK)
		}
	}
}
