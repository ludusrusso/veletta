# FY on the Veletta prototype

From the Veletta repository, prepare a new checkout from your FY Local Stack
checkout. The command uses the tracked files from the current working tree
and resolves the www and fy-server source repositories beside it.

```sh
prototype/fy/prepare.py ~/develop/fy/fy-local-stack ~/develop/fy/fy-satl
vlt register ~/develop/fy/fy-satl
vlt fy-proto start
vlt fy-proto e2e e2e/tests/stack.spec.ts
```

The shared platform supplies the `kind-satl` context, the `fy` namespace and
Envoy on host port 18180. Veletta reads the hostnames from FY's Kubernetes
HTTPRoutes and activates their Portless HTTPS routes. During startup, the preflight
command applies the FY mocks Service. The app pods map the mock provider
hostnames to its ClusterIP and trust the local CA generated for the mocks.

The prototype builds www and fy-server from the selected local checkouts,
including uncommitted changes. Tilt and the E2E suite use the same selection.

```sh
vlt fy-proto use
vlt fy-proto use www ~/develop/fy/www-feature
vlt fy-proto e2e e2e/tests/companies-map.spec.ts
vlt fy-proto use www --default
```

Veletta stores overrides in `satl-repositories.yaml` in the prepared checkout.
If the source checkout has a `satl-repositories.yaml`, preparation copies it.

The FY database, fy-server API, NATS and NATS monitor are forwarded to localhost
ports 25433, 25151, 24322 and 28322 respectively. The SEO tests use www directly
on port 23000 to verify its canonical-domain redirects. `vlt fy-proto reset`
restores the FY prototype's canonical seed.
