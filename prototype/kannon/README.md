# Kannon on the shared satl cluster

Prepare a new project from the local stack and its sibling `kannon` and `kannon-ui` checkouts. To set different default checkouts, set `KANNON_CHECKOUT` and `KANNON_UI_CHECKOUT` before preparing.

```sh
./prototype/kannon/prepare ~/develop/kannon/k-home/local-stack ~/develop/kannon/kannon-satl
satl setup
satl register ~/develop/kannon/kannon-satl
satl kannon-proto start
satl kannon-proto smoke
```

Open [the console](https://console-proto.kannon.localhost) and sign in as `dev@kannon.test` with `local-dev-password`. The smoke command checks the seeded Domain through [the REST API](https://api-proto.kannon.localhost) and signs in through the console. View build and deployment logs in [Tilt](https://tilt-proto.kannon.localhost).

Tilt builds directly from the selected checkouts and watches local changes. The console and its seed image use the same UI checkout. Select a worktree or return to the prepared default while the stack is running.

```sh
satl kannon-proto use
satl kannon-proto use kannon-ui ~/develop/kannon/kannon-ui-feature
satl kannon-proto use kannon-ui --default
```

The UI image build adds the prototype console hostname to the local login allowlist. Preparation generates an independent API token and auth secret under the project's `.state` directory. The shared Gateway routes HTTPS traffic to the `kannon` namespace, where Tilt deploys the console, core, Postgres and NATS.
