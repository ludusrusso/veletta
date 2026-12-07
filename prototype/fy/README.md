# FY on the SATL prototype

From the SATL repository, prepare a new checkout from your FY Local Stack
checkout. The command uses the tracked files from the current working tree
and resolves the www and fy-server source repositories beside it.

```sh
prototype/fy/prepare.py ~/develop/fy/fy-local-stack ~/develop/fy/fy-satl
satl register ~/develop/fy/fy-satl
satl fy-proto start
satl fy-proto e2e e2e/tests/stack.spec.ts
```

The shared platform supplies the `kind-satl` context, the `fy` namespace and
Envoy on host port 18180. SATL reads the hostnames from FY's Kubernetes
HTTPRoutes and activates their Portless HTTPS routes. During startup, the preflight
command applies the FY mocks Service. The app pods map the mock provider
hostnames to its ClusterIP and trust the local CA generated for the mocks.

The prototype builds www and fy-server from the selected local checkouts,
including uncommitted changes. Tilt and the E2E suite use the same selection.

```sh
satl fy-proto use
satl fy-proto use www ~/develop/fy/www-feature
satl fy-proto e2e e2e/tests/companies-map.spec.ts
satl fy-proto use www --default
```

SATL stores overrides in `satl-repositories.yaml` in the prepared checkout.
If the source checkout has a `satl-repositories.yaml`, preparation copies it.

The FY database, fy-server API, NATS and NATS monitor are forwarded to localhost
ports 25433, 25151, 24322 and 28322 respectively. The SEO tests use www directly
on port 23000 to verify its canonical-domain redirects. `satl fy-proto reset`
restores the FY prototype's canonical seed.
