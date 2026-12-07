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

The prototype uses source builds of www and fy-server. To use different source
checkouts, update `satl-repositories.yaml` in the prepared checkout. Set
`FY_WWW_DIR` to the corresponding www path when running the E2E command.

The FY database, fy-server API, NATS and NATS monitor are forwarded to localhost
ports 25433, 25151, 24322 and 28322 respectively. The SEO tests use www directly
on port 23000 to verify its canonical-domain redirects. `satl fy-proto reset`
restores the FY prototype's canonical seed.
