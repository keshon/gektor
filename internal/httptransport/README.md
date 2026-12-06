# Working on HTTP transport

`httptransport` owns destination policy, DNS validation, proxy selection and the
HTTP clients GEKTOR uses. Callers choose the trust boundary; this package does not
know which feature is making the request.

## Reading path

- `httptransport.go`: `Client`, `NetworkClient`, destination validation and
  dialing through validated literal addresses.
- `proxy.go`: saved and environment proxy selection, `TrustedTransport`, and
  proxied connection setup.
- `url.go`: `Normalize` and the public-address rules.
- `zz_http_client_test.go`, `zz_proxy_test.go`, `zz_url_test.go`: policy,
  redirect, proxy and URL tests.

## Contracts to preserve

- `TrustedTransport` is for operator-configured service endpoints such as model
  APIs and OAuth. It applies proxy settings but does not validate destinations.
  Keep it separate from the untrusted network path.
- `Client` and `NetworkClient` validate request URLs, redirects and every resolved
  address before connecting. Dial the validated literal; never resolve the
  hostname a second time.
- `Normalize` rejects non-HTTP schemes, userinfo, encoded hosts, local names and
  non-public addresses. `allowLoopback` exists only for probing a local dev
  server; it does not turn the client into a general private-network client.
- Proxy errors and unsupported proxy schemes are returned, not ignored. The
  policy transport caches one route per upstream proxy and applies the same
  address checks to proxied connections.
- A caller that supplies an override transport owns its behavior. The validation
  wrapper still checks request and redirect URLs.

## Tests

Tests clear proxy environment variables before asserting routing so the host
environment cannot change the result. Run `go test ./internal/httptransport`;
use `go test -race ./internal/httptransport` when changing shared transport
state or proxy caches. Test files carry a `zz_` prefix so production files sort
first.

Follow the [Go architecture skill](../../.agents/skills/go-architecture/SKILL.md).
