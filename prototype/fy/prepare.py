#!/usr/bin/env python3
"""Prepare a Veletta FY checkout from the tracked files in fy-local-stack."""

import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile


TRACKED_PATHS = (
    "Tiltfile", "stack.yaml", "mise.toml", "package.json", "pnpm-lock.yaml",
    "pnpm-workspace.yaml", "playwright.config.ts", "docker", "e2e", "mocks", "seed",
    "k8s/postgres.yaml", "k8s/nats.yaml", "k8s/mocks.yaml", "k8s/fy-server.yaml",
    "k8s/seed-assets.yaml", "k8s/www.yaml", "k8s/gateway.yaml",
    "scripts/e2e.sh", "scripts/fy-server-build.sh", "scripts/mocks-hosts.sh",
    "scripts/mocks-tls.sh", "scripts/reset.sh", "scripts/seed.sh",
)
PORTS = {"15433": "25433", "15151": "25151", "14322": "24322", "18322": "28322"}


def replace_once(text, old, new):
    if text.count(old) != 1:
        raise ValueError(f"FY source has changed around {old!r}")
    return text.replace(old, new, 1)


def remove_between(text, first, last):
    before, remainder = text.split(first, 1)
    return before + last + remainder.split(last, 1)[1]


def copy_tracked(source, target):
    output = subprocess.check_output(
        ["git", "-C", source, "ls-files", "-z", "--", *TRACKED_PATHS]
    )
    for name in output.decode().split("\0"):
        if not name:
            continue
        path = Path(name)
        if any(part.startswith(".") for part in path.parts) or path.suffix in {".pem", ".key"}:
            continue
        original = source / path
        if original.is_symlink() or not original.is_file():
            raise ValueError(f"Expected a regular tracked file at {original}")
        dest = target / path
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(original, dest)


def adapt_tilt(text):
    text = replace_once(text, "LOCAL_STACK_CONTEXT = 'kind-fy-local-stack'",
                        "LOCAL_STACK_CONTEXT = 'kind-veletta'")
    text = replace_once(text, "REPOSITORIES = STACK.get('repositories') or {}",
                        "REPOSITORIES = read_yaml('veletta.yaml').get('repositories') or {}")
    text = remove_between(text, "config.define_string('config',", "TILT_ARGS = config.parse()")
    text = remove_between(text, "GLOBAL_CONFIG = TILT_ARGS.get('config')", "def expand_home(")
    text = replace_once(text, "def expand_home(", "GLOBAL_CONFIG = 'satl-repositories.yaml'\n\n\ndef expand_home(")
    text = remove_between(text, "# A repository the config leaves out", "def load_stack(")
    text = replace_once(text, "def load_stack(", """# Tilt watches the override file and reloads the build contexts when Veletta switches checkouts.
def load_repositories(path):
    overrides = (read_yaml(path, default={}) or {}).get('repositories') or {}
    return {
        name: os.path.abspath(expand_home(overrides.get(name, spec['path'])))
        for name, spec in REPOSITORIES.items()
    }


def load_stack(""")
    text = replace_once(
        text, """    fail("The Local Stack refuses the Kubernetes context '%s'. Start it with 'fyls start', " % k8s_context() +
         "or run Tilt with '--context %s'." % LOCAL_STACK_CONTEXT)""",
        """    fail("The FY prototype requires Kubernetes context '%s', got '%s'." %
         (LOCAL_STACK_CONTEXT, k8s_context()))""",
    )
    text = remove_between(text, "        elif mode == 'image':", "        else:")
    text = replace_once(
        text, """fail("%s: service '%s' has mode '%s'; want source or image" % (path, name, mode))""",
        """fail("%s: service '%s' has mode '%s'; the Veletta prototype requires source mode" % (path, name, mode))""",
    )
    text = replace_once(text, "    'k8s/namespace.yaml',\n", "")
    text = replace_once(text, "k8s_resource(new_name='namespace', objects=['fy:namespace'], labels=['datastores'])\n", "")
    text = text.replace(", resource_deps=['namespace']", "").replace("'namespace', ", "")
    text = remove_between(text, "def gateway():", "MOCKS_TLS_DIR")
    text = replace_once(text, "MOCKS_TLS_DIR = '.build/mocks-tls'", """k8s_yaml('k8s/gateway.yaml')
k8s_resource(
    new_name='gateway',
    objects=['site:httproute', 'mocks:httproute', 'mail:httproute'],
    labels=['gateway'],
)

MOCKS_TLS_DIR = '.build/mocks-tls'
MOCKS_IP = str(local(
    ['kubectl', '--context', LOCAL_STACK_CONTEXT, '-n', 'fy', 'get', 'service', 'mocks',
     '-o', 'jsonpath={.spec.clusterIP}'], quiet=True,
)).strip()
if not MOCKS_IP or MOCKS_IP == 'None':
    fail('The FY mocks Service has no ClusterIP. Start the project through Veletta.')

MOCKS_HOSTS = str(local(
    ['bash', '-c', 'source scripts/mocks-hosts.sh; printf "%s\\\\n" "${MOCKS_PROVIDER_HOSTS[@]}"'],
    quiet=True,
)).strip().split('\\n')


def add_mock_host_aliases(deployment):
    pod = deployment['spec']['template']['spec']
    if not pod.get('hostAliases'):
        pod['hostAliases'] = []
    pod['hostAliases'].append({'ip': MOCKS_IP, 'hostnames': MOCKS_HOSTS})


def with_mock_host_aliases(path, name):
    objects = decode_yaml_stream(read_file(path))
    for obj in objects:
        if obj['kind'] == 'Deployment' and obj['metadata']['name'] == name:
            add_mock_host_aliases(obj)
    return encode_yaml_stream(objects)""")
    text = remove_between(text, "    local_resource(\n        'mocks-dns',", "    docker_build(")
    text = replace_once(text, "        resource_deps=['mocks-dns'],\n", "")
    text = remove_between(text, "LOCAL_REGISTRY =", "FY_SERVER_BUILD_DIR")
    text = remove_between(text, "def image_of(name):", "def fy_server():")
    text = remove_between(text, "    if svc['mode'] == 'image':", "    src = svc['path']")
    text = replace_once(text, "k8s_yaml('k8s/fy-server.yaml')",
                        "k8s_yaml(with_mock_host_aliases('k8s/fy-server.yaml', 'fy-server'))")
    text = replace_once(text, "\nimages()\n", "\n")
    text = replace_once(text, "def www_manifest(image):", "def www_manifest():")
    text = replace_once(text, "            if image:\n                container['image'] = image",
                        "            add_mock_host_aliases(o)")
    text = remove_between(text, "    if svc['mode'] == 'image':", "    src = svc['path']")
    text = replace_once(text, "www_manifest(None)", "www_manifest()")
    text = replace_once(
        text, "labels=['www'], links=links, resource_deps=['mocks', 'seed'])",
        "labels=['www'], links=links, resource_deps=['mocks', 'seed'], port_forwards=['23000:3000'])",
    )
    for group, labels in {
        "infrastructure": ["datastores", "gateway", "mocks"],
        "application": ["fy-server", "www"],
        "tasks": ["seed"],
    }.items():
        for label in labels:
            text = text.replace(f"labels=['{label}']", f"labels=['{group}']")
    return text


def adapt_files(checkout):
    tiltfile = checkout / "Tiltfile"
    tiltfile.write_text(adapt_tilt(tiltfile.read_text()))

    gateway = checkout / "k8s/gateway.yaml"
    routes = gateway.read_text().split("\n---\n")
    routes = [route for route in routes if "\nkind: HTTPRoute\n" in route]
    if len(routes) != 3:
        raise ValueError("Expected three FY HTTPRoutes")
    gateway.write_text("---\n".join(
        route[route.index("apiVersion:"):].replace(
            "sectionName: http", "sectionName: fy" if i == 0 else "sectionName: fy-sub",
        ).replace(
            "fy.localhost, farmaceuticayounger.science, farmaceuticayoungerxscience",
            "fy.localhost",
        ).rstrip() + "\n"
        for i, route in enumerate(routes)
    ))

    mocks = checkout / "k8s/mocks.yaml"
    deploy, service = mocks.read_text().split("\n---\n")
    mocks.write_text(deploy.replace(
        "the provider hosts CoreDNS sends here (scripts/mocks-dns.sh),",
        "the provider hosts the FY app pods map to this Service,",
    ) + "\n")
    (checkout / "k8s/mocks-service.yaml").write_text(service)

    for name in ["k8s/fy-server.yaml", "k8s/www.yaml"]:
        path = checkout / name
        path.write_text(path.read_text().replace("CoreDNS sends", "FY pod host aliases send"))

    for name in ["Tiltfile", "scripts/seed.sh", "scripts/e2e.sh"]:
        path = checkout / name
        text = path.read_text()
        for old, new in PORTS.items():
            text = text.replace(old, new)
        path.write_text(text)

    e2e = checkout / "scripts/e2e.sh"
    text = replace_once(
        e2e.read_text(), 'cd "$root"', 'cd "$root"\n'
        'export FYLS_CONTEXT=kind-veletta\n'
        'export FY_WWW_ORIGIN=http://127.0.0.1:23000\n'
        'export FY_WWW_DIR="${SATL_REPO_WWW:-${FY_WWW_DIR:?run E2E through vlt fy e2e}}"',
    )
    e2e.write_text(
        text.replace("# `fyls test` runs it after checking that the stack is ready, and sets FY_WWW_DIR to the www checkout in use\n"
                     "# and FYLS_CONTEXT to the Local Stack's context.",
                     "# Veletta supplies the selected www checkout through SATL_REPO_WWW.")
            .replace("run 'fyls start --wait', then 'fyls status'", "start FY through Veletta")
            .replace("See 'fyls logs seed', or run 'fyls reset'.", "Check the seed resource in Tilt.")
    )

    companies_map = checkout / "e2e/tests/companies-map.spec.ts"
    companies_map.write_text(replace_once(
        companies_map.read_text(), "run the E2E Suite through fyls test",
        "run the E2E Suite through vlt fy e2e",
    ))

    seo = checkout / "e2e/tests/seo.spec.ts"
    text = replace_once(
        seo.read_text(),
        'const SITE_URL = "https://www.farmaceuticayounger.science";',
        '''const SITE_URL = "https://www.farmaceuticayounger.science";
const FY_WWW_ORIGIN = process.env.FY_WWW_ORIGIN ?? "http://127.0.0.1:23000";''',
    )
    text = replace_once(text, '${FY_INGRESS_ORIGIN}/blog?from=apex', '${FY_WWW_ORIGIN}/blog?from=apex')
    text = replace_once(text, '${FY_INGRESS_ORIGIN}/blog?from=local', '${FY_WWW_ORIGIN}/blog?from=local')
    seo.write_text(replace_once(
        text,
        '  test("redirects historical Farma Acronimi aliases to their exact article paths"',
        '''  test("shared ingress rejects public and look-alike hostnames", async ({ request }) => {
    for (const host of ["farmaceuticayounger.science", "farmaceuticayoungerxscience"]) {
      const response = await request.get(`${FY_INGRESS_ORIGIN}/blog`, {
        headers: { host },
        maxRedirects: 0,
      });
      expect(response.status()).toBe(404);
      expect(response.headers().location).toBeUndefined();
    }
  });

  test("redirects historical Farma Acronimi aliases to their exact article paths"''',
    ))

    blog = checkout / "e2e/tests/blog-go.spec.ts"
    text = replace_once(blog.read_text(), 'import { kindNode } from "../support/env";\n', "")
    text = replace_once(
        text,
        '''  execFileSync("docker", [
    "exec",
    kindNode(),
    "pkill",
    paused ? "-STOP" : "-CONT",
    "-f",
    "fy-server service",
  ]);''',
        '''  execFileSync("kubectl", [
    "--context", "kind-veletta", "--namespace", "fy",
    "exec", "deploy/fy-server", "--",
    "sh", "-ec", 'kill "-$1" $(pidof fy-server)', "signal",
    paused ? "STOP" : "CONT",
  ]);''',
    )
    blog.write_text(text)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("destination", type=Path)
    args = parser.parse_args()
    source = args.source.resolve()
    destination = args.destination.absolute()
    if destination.exists() or destination.is_symlink():
        parser.error(f"destination already exists: {destination}")

    try:
        # Keep a partial or incompatible checkout out of the requested destination.
        with tempfile.TemporaryDirectory(prefix=".fy-satl-", dir=destination.parent) as temp:
            checkout = Path(temp) / "checkout"
            checkout.mkdir()
            copy_tracked(source, checkout)
            adapt_files(checkout)
            profile_path = source / "veletta.yaml"
            if profile_path.is_file():
                profile = replace_once(profile_path.read_text(), "root: ../fy-satl\n", "root: .\n")
            else:
                profile = Path(__file__).with_name("veletta.yaml").read_text()
            for directory in ("www.farmaceuticayounger.science", "fy-server"):
                relative_path = os.path.relpath(source.parent / directory, destination)
                profile = replace_once(profile, f"path: ../{directory}",
                                       f"path: {json.dumps(relative_path, ensure_ascii=False)}")
            for asset in ("fork-prepare.py", "fork.Tiltfile"):
                shutil.copy2(Path(__file__).with_name(asset), checkout / asset)
            if "forkPrepare:" not in profile:
                profile += "\nforkPrepare: fork-prepare.py\n"
            (checkout / "veletta.yaml").write_text(profile)

            overrides = source / "satl-repositories.yaml"
            if overrides.is_file():
                shutil.copyfile(overrides, checkout / overrides.name)
            os.rename(checkout, destination)
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        parser.exit(1, f"prepare FY: {error}\n")


if __name__ == "__main__":
    main()
