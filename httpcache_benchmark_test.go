package httpcache

import (
	"bytes"
	"io"
	"net/http"
	"testing"
	"time"
)

// benchmarkBackend answers every request with a cacheable response, without network
type benchmarkBackend struct{}

func (benchmarkBackend) RoundTrip(req *http.Request) (*http.Response, error) {
	h := http.Header{}
	h.Set("Cache-Control", "max-age=600")
	h.Set("Vary", "Accept")
	h.Set("Date", time.Now().UTC().Format(time.RFC1123))
	return &http.Response{
		StatusCode: http.StatusOK,
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     h,
		Body:       io.NopCloser(bytes.NewReader([]byte(`{"a":1}`))),
		Request:    req,
	}, nil
}

func BenchmarkRoundTrip(b *testing.B) {
	for _, tc := range []struct {
		name    string
		shared  bool
		noCache bool
	}{
		{name: "hit"},
		{name: "hit shared", shared: true},
		{name: "store", noCache: true},
		{name: "store shared", shared: true, noCache: true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			tp := NewMemoryCacheTransport()
			tp.Transport = benchmarkBackend{}
			tp.Shared = tc.shared
			req, _ := http.NewRequest(http.MethodGet, "http://example.com/", http.NoBody) // skipcq: GO-S1028 test URL, the transport never requests it
			req.Header.Set("Accept", "application/json")
			if tc.noCache {
				// the cached response is never used, so every request is stored again
				req.Header.Set("Cache-Control", "no-cache")
			}
			doBenchmarkRequest(b, tp, req)

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				doBenchmarkRequest(b, tp, req)
			}
		})
	}
}

func doBenchmarkRequest(b *testing.B, tp *Transport, req *http.Request) {
	resp, err := tp.RoundTrip(req)
	if err != nil {
		b.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}
