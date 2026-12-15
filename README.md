httpcache
=========

This a fork of github.com/gregjones/httpcache which includes various fixes.
Original backends are removed since are not used by KrakenD.

Used by [krakend-httpcache](https://github.com/krakend/krakend-httpcache).

[![Go Reference](https://pkg.go.dev/badge/github.com/krakend/httpcache.svg)](https://pkg.go.dev/github.com/krakend/httpcache)

Package httpcache provides a http.RoundTripper implementation that works as a mostly [RFC 7234](https://tools.ietf.org/html/rfc7234) compliant cache for http responses.

By default it behaves as a 'private' cache (i.e. for a web-browser or an API-client). Set `Transport.Shared` to `true` when several users share the cache, as in a proxy or a gateway: it then follows the [RFC 9111](https://www.rfc-editor.org/rfc/rfc9111) rules of a shared cache. Responses marked as `private` are not stored, nor responses to requests with `Authorization` or `Cookie` unless the response allows it, `s-maxage` takes priority over `max-age`, and the `Set-Cookie` header is never stored.

This project isn't actively maintained; it works for what I, and seemingly others, want to do with it, and I consider it "done". That said, if you find any issues, please open a Pull Request and I will try to review it. Any changes now that change the public API won't be considered.

License
-------

-	[MIT License](LICENSE.txt)
