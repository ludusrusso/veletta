# Veletta

<img src="pkg/dashboard/ui/brand/veletta-marchio.svg" alt="Veletta" width="320">

Switch worktrees. Your stack and tests follow.

Veletta is a Go CLI for running several local Tilt projects. The command is `vlt`. Its registry maps a short project ID to a checkout, a Kind cluster, a Tilt port and HTTPS routes. The dashboard reads the registry even when Docker is not running.

Run `vlt llm` to print the agent guide bundled with your installed version. It covers project discovery, startup, worktree selection and running project checks. The source is [llm.txt](pkg/cli/llm.txt).

Use `vlt PROJECT --help` to see the actions and profile commands for a registered project. Run `vlt completion --help` for shell completion instructions.

## Philosophy

When an AI agent changes an application, one of its most important jobs is to verify that the change works across the whole stack. A UI change, for example, can pass its component tests and still fail when a user submits a form and the API writes to the database.

Veletta's goal is to let agents create a local fork of the entire application stack for that kind of verification. An agent can point a service at its worktree, run it alongside the project's other services and exercise the user flow through a local HTTPS route. If the end-to-end check fails, the agent can fix the change and rerun the same check before pushing, without waiting for CI or a remote deployment.

## Fork a shared environment

```sh
vlt fy fork fy-2
vlt fy-2 routes
vlt fy-2 status --json
vlt fy-2 terminate --yes
```

Start the parent first. The fork command requires Python 3 and creates a namespace, scoped credentials, gateway listeners and a private stack directory. The overview groups forks under their parent. Open the parent to see its children, or follow the breadcrumb from a child. Only a root can be forked.

The child starts from the deployed images and manifests. Its generated Tiltfile watches its own `stack.yaml`. To test a code change, add a build pointing at the agent’s worktree in the child's Tiltfile or deploy an updated image in its manifest. A profile can set `forkPrepare` to an executable path relative to the source checkout. Veletta runs it inside the child directory, with the parent checkout path and child ID as arguments, before starting Tilt. FY uses this hook to generate its private mocks certificate and build the frontend and API from the selected repositories. Use `vlt fy-2 use www /path/to/worktree` to switch the fork to your changes. Profiles without a hook start from the deployed images. Project-specific test commands stay in the source checkout. Hostnames embedded in compiled application code may require a rebuild.

Veletta provisions a fresh PVC for each bound `standard` filesystem claim. It temporarily scales down the source Deployments and StatefulSets that use those claims, waits for their pods to terminate, streams the files with numeric ownership and permissions, then restores the original replica counts. Size the local disk for one full copy per child. Ephemeral storage starts fresh. Terminating a fork removes its runtime environment and registry entry. Its private directory, which can contain application secrets and agent edits, stays on disk.

## Dashboard

On macOS, the [SwiftBar menu](docs/swiftbar.md) shows active projects and opens their dashboards and routes.

The overview shows which projects are registered and the readiness of their Kubernetes workloads.

![FY and Kannon in the local projects dashboard](docs/screenshots/projects.png)

Open a project to find its HTTPS routes and available CLI commands.

![Kannon project page with namespace, Tilt port, HTTPS routes and smoke command](docs/screenshots/kannon.png)

## Installation

```sh
make install
vlt list
vlt service install
vlt service status
```

Veletta requires Go 1.24 or later. The Makefile installs the binary in `~/.local/bin`, which must be on your `PATH`. The service starts the dashboard at http://127.0.0.1:17640 and runs it when you log in. On Linux, it requires a systemd user session. To stop the service and remove it from login, run `vlt service uninstall`. To run the dashboard in the foreground instead, use `vlt serve 127.0.0.1:17641`.

If you are upgrading from `satl` and installed the login service, run `vlt service uninstall` and then `vlt service install` after `make install` so that the service points to the new binary. Veletta reuses the existing registry in `~/.satl`.

## Shared prototype for FY and Kannon

`vlt setup` creates a Kind cluster named `veletta`, with Envoy Gateway and project namespaces for `fy`, `kannon` and `redcarbon`. It requires Docker, Kind, kubectl, Tilt, Portless, and a configured local HTTPS proxy. The first run downloads the Envoy Gateway controller and verifies its checksum. Traffic flows like this:

```text
browser → Portless HTTPS → 127.0.0.1:18180 → Envoy → HTTPRoute → Service
```

With the original checkouts available, run these commands from the repository root.

```sh
make install
vlt setup
prototype/fy/prepare.py ~/develop/fy/fy-local-stack ~/develop/fy/fy-satl
prototype/kannon/prepare ~/develop/kannon/kannon-local-stack ~/develop/kannon/kannon-satl
vlt register ~/develop/fy/fy-satl
vlt register ~/develop/kannon/kannon-satl
vlt fy start
vlt kannon start
vlt fy e2e
vlt kannon smoke
```

Each checkout has its profile in `veletta.yaml`. Public hostnames and backends are declared in the `HTTPRoute` resources of the project namespace. `vlt PROJECT routes` lists the URLs. While the stack runs, the dashboard service updates the Portless aliases from the routes the Gateway has accepted. Veletta publishes Tilt at `https://tilt.<id>.localhost`. The project owns `<id>.localhost` and its subdomains. Shared profiles default to cluster `veletta`, namespace `<id>` and the directory containing the profile. For example, RedCarbon needs only these settings to identify the stack and wait for its workloads:

```yaml
id: redcarbon
tiltPort: 11350
readyResources: [postgres, console, gateway]
```

Both `prepare` scripts create new directories. Once the projects are registered, use their `vlt` commands directly. FY uses its usual development URLs, so stop the original FY stack before starting it. Kannon uses separate aliases, such as `https://console-proto.kannon.localhost`, so it can run alongside the old stack.

`start` waits for the Tilt resources listed in the profile. `status --json` reports the resources that are not ready yet. `stop` stops Tilt and scales the project's Deployments and StatefulSets to zero, keeping PVCs and replica counts for the next start. `terminate --yes` deletes the namespace and its data. The next `start` recreates the namespace. The dashboard stays available at http://127.0.0.1:17640.

Each Tilt process uses its own kubeconfig. NetworkPolicies allow traffic between pods of the same project, DNS lookups, and ingress from the Gateway. Application routes belong to the project namespace, and each Envoy listener accepts routes only from its assigned namespace. Tilt scripts run under your user account, so only use trusted checkouts. In this version, the bootstrap supports FY, Kannon and RedCarbon explicitly.

## Switching worktrees

`use` lists the project's repositories, their active checkouts and the Tilt resources that use them. A switch applies to every resource of that repository. For example, the Kannon console and its init container both use the `kannon-ui` checkout.

```sh
vlt kannon use
vlt kannon use kannon-ui ~/worktrees/kannon-ui-feature && vlt kannon smoke
vlt kannon use kannon-ui --default
```

When the stack is running, Tilt reloads the selection and uses the worktree files directly, including uncommitted changes, and the CLI waits for the affected resources. When the stack is stopped, the CLI saves the selection for the next start. If the deployment fails, the path stays selected so you can fix the checkout or go back with `--default`.

In the `veletta.yaml` profile, each entry under `repositories` has a `path` (the default checkout), `resources` (the affected Tilt resources) and an optional `marker` (a file that must exist in the checkout). The Tiltfile reads those paths and applies the local selections from `satl-repositories.yaml`. Profile commands receive the effective paths in variables such as `SATL_REPO_KANNON_UI` and `SATL_REPO_WWW`.

## Registering a project with a dedicated cluster

The CLI reads the YAML profile when you register a project. JSON profiles are also accepted. The checkout must contain a Tiltfile. The `root` path is relative to the profile; alternatively, pass an explicit checkout path as the second argument to `register`. The registry and private state live in `~/.satl`; set `SATL_HOME` to keep them somewhere else.

To give Kind exposed ports, mounts or a custom topology, set `kindConfig` in the profile to a file relative to the checkout.

A new project uses the built-in lifecycle and can add commands, each given as an executable followed by its arguments. Commands run from the checkout root. Each project needs its own cluster and Tilt port. See [examples/native](examples/native) for a complete example.

```sh
vlt register examples/native
vlt demo start
vlt demo status --json
vlt demo e2e
vlt demo stop
```

The example requires Docker, Kind, Tilt, Python 3, and Portless with its HTTPS proxy running and its CA trusted. The Tiltfile creates a namespace in the cluster and starts a small local HTTP server, and the HTTPS route forwards requests to that server. `start` waits for the Tilt API. Readiness of individual resources depends on the Tiltfile, so you may need to rerun the e2e command once the server is ready.

`stop` stops Tilt and the Kind node containers, keeping their volumes. `start` starts them again. `terminate --yes` deletes the cluster. In every profile, `start`, `stop`, `status` and `terminate` are reserved for Veletta. Older registrations that override any of these commands are disabled. To reuse such an ID, register a native profile with that name.

## Adding a subdomain to a dedicated-cluster profile

```sh
vlt demo route preview 18791
```

The same action is available on the project page of the dashboard. It publishes https://preview.demo.localhost through Portless right away, saves the route and restores it on the next start. The upstream service must listen on the given local port. Entries under `links` in a profile open HTTPS addresses that the project already manages. The CLI runs the entries under `commands` and passes their output, errors and exit code straight through to agents.

## License

Veletta uses the [MIT License](LICENSE). The bundled htmx library uses the
[Zero-Clause BSD license](pkg/dashboard/ui/vendor/LICENSE).

The dashboard refreshes resource status and namespace usage every 15 seconds.
Open a project to see Deployments, StatefulSets, DaemonSets, Jobs and CronJobs directly from Kubernetes, even when Tilt is stopped. CPU is measured in
millicores (1000m = one core) and RAM in MiB, summed across pods with samples
in the project's namespace. Run `vlt setup` to install Metrics Server and
grant each shared project read access to its own pod metrics. The dashboard
shows “Metrics unavailable” until Kubernetes returns samples.
