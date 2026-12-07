#!/usr/bin/env python3
"""Prepare FY's worktree builds and private mocks TLS for a Veletta fork."""
import base64
import json
from pathlib import Path
import shutil
import subprocess
import sys

source = Path(sys.argv[1])
child = sys.argv[2]
scripts = Path("scripts")
scripts.mkdir()
for name in ("mocks-tls.sh", "mocks-hosts.sh", "fy-server-build.sh"):
    shutil.copy2(source / "scripts" / name, scripts / name)
hosts = scripts / "mocks-hosts.sh"
hosts.write_text(hosts.read_text().replace("fy.localhost", child + ".localhost")
                 .replace("mocks.fy.svc", "mocks." + child + ".svc"))
tls = Path(".build/mocks-tls")
subprocess.run([scripts / "mocks-tls.sh", tls], check=True)
shutil.copy2(source / "docker/fy-server.Dockerfile", "fy-server.Dockerfile")
stack = Path("stack.yaml")
objects = [json.loads(doc) for doc in stack.read_text().split("\n---\n")]
for obj in objects:
    name = obj["metadata"]["name"]
    if obj["kind"] == "ConfigMap" and name == "mocks-ca":
        obj["data"]["ca.crt"] = (tls / "ca.crt").read_text()
    if obj["kind"] == "Secret" and name == "mocks-tls":
        obj["data"] = {key: base64.b64encode((tls / key).read_bytes()).decode() for key in ("tls.crt", "tls.key")}
    if obj["kind"] == "Deployment" and name in ("fy-server", "www"):
        container = obj["spec"]["template"]["spec"]["containers"][0]
        container["image"] = child + "-" + name
        if name == "www":
            users = next(env["value"] for env in container["env"] if env["name"] == "NEXT_PUBLIC_DEV_LOGIN_USERS")
            Path("dev-login-users.json").write_text(users)
stack.write_text("\n---\n".join(json.dumps(obj, indent=2) for obj in objects))
shutil.copy2(Path(__file__).with_name("fork.Tiltfile"), "Tiltfile")
