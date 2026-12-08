"""Embedded helper for a fork on Veletta's single-node Kind cluster."""
import base64
import contextlib
import copy
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import sys
import time
import uuid

platform, project_manifest, action, parent, child, *options = sys.argv[1:]
platform = Path(platform)
admin = ["kubectl", "--kubeconfig", str(platform / "kubeconfig"), "--context", "kind-veletta"]
gateway_ns = "envoy-gateway-system"
gateway = "gateway/local-stack"


def k(*args, ns=None, obj=None, raw=None):
    cmd = admin + (["-n", ns] if ns else []) + list(args)
    return subprocess.check_output(cmd, input=json.dumps(obj) if obj is not None else raw, text=True)


def get(resource, ns=None):
    return json.loads(k("get", resource, "-o", "json", ns=ns))


def items(resource, ns=parent):
    return get(resource, ns)["items"]


def listeners(add):
    gw = get(gateway, gateway_ns)
    current = gw["spec"]["listeners"]
    patch = [{"op": "test", "path": "/metadata/resourceVersion", "value": gw["metadata"]["resourceVersion"]}]
    for suffix in ("", "-sub"):
        name = child + suffix
        found = next((i for i, listener in enumerate(current) if listener["name"] == name), None)
        if add:
            if found is not None:
                raise ValueError(f"gateway listener {name} already exists")
            entry = {"name": name, "port": 80, "protocol": "HTTP",
                     "hostname": ("*." if suffix else "") + child + ".localhost",
                     "allowedRoutes": {"namespaces": {"from": "Selector", "selector": {
                         "matchLabels": {"kubernetes.io/metadata.name": child}}}}}
            patch.append({"op": "add", "path": "/spec/listeners/-", "value": entry})
        elif found is not None:
            if current[found].get("hostname") != ("*." if suffix else "") + child + ".localhost":
                raise ValueError(f"unexpected owner for listener {name}")
            patch.append({"op": "remove", "path": f"/spec/listeners/{found}"})
            current.pop(found)
    if len(patch) > 1:
        k("patch", gateway, "--type=json", "-p", json.dumps(patch), ns=gateway_ns)


def discard():
    existing = k("get", "namespace", child, "--ignore-not-found", "-o", "json")
    if existing:
        labels = json.loads(existing)["metadata"]["labels"]
        if labels.get("veletta.local/parent") != parent:
            raise ValueError(f"namespace {child} belongs to another project")
    listeners(False)
    k("delete", "namespace", child, "--ignore-not-found", "--wait=true")
    k("delete", "clusterrolebinding", "satl-tilt-" + child, "--ignore-not-found")
    (platform / (child + ".kubeconfig")).unlink(missing_ok=True)


def configure():
    k("apply", "-f", "-", raw=project_manifest.replace("PROJECT", child))
    for _ in range(60):
        token = get("secret/satl-tilt-token", child).get("data", {}).get("token")
        if token:
            break
        time.sleep(0.5)
    else:
        raise ValueError("fork service account did not receive a token")
    config = json.loads(k("config", "view", "--minify", "--flatten", "--raw", "-o", "json"))
    config["users"] = [{"name": child, "user": {"token": base64.b64decode(token).decode()}}]
    config["contexts"][0]["context"].update(user=child, namespace=child)
    (platform / (child + ".kubeconfig")).write_text(json.dumps(config))


def clean(resource):
    meta = resource["metadata"]
    resource["metadata"] = {"name": meta["name"], "namespace": child, "labels": meta.get("labels", {})}
    annotations = {k: v for k, v in meta.get("annotations", {}).items()
                   if not k.startswith(("kubectl.kubernetes.io/", "deployment.kubernetes.io/", "pv.kubernetes.io/",
                                        "volume.kubernetes.io/", "tilt.dev/"))}
    if annotations:
        resource["metadata"]["annotations"] = annotations
    resource.pop("status", None)
    return resource


def rewrite(value, ips):
    if isinstance(value, dict):
        return {k: rewrite(v, ips) for k, v in value.items()}
    if isinstance(value, list):
        return [rewrite(v, ips) for v in value]
    if isinstance(value, str):
        value = re.sub(r"(?<![a-zA-Z0-9-])" + re.escape(parent) + r"(?=\.localhost\b|\.svc\b)", child, value)
        for old, new in ips.items():
            value = re.sub(r"(?<![a-zA-Z0-9.-])" + re.escape(old) + r"(?![a-zA-Z0-9.-])", new, value)
    return value


def create_claims(claims):
    for claim in claims:
        spec = claim["spec"]
        if (claim["status"]["phase"] != "Bound" or spec.get("volumeMode", "Filesystem") != "Filesystem"
                or spec.get("storageClassName") != "standard"):
            raise ValueError(f"unsupported or unbound claim {claim['metadata']['name']}")
        obj = clean(claim)
        obj["spec"] = {key: spec[key] for key in ("accessModes", "resources", "storageClassName")}
        k("create", "-f", "-", obj=obj)


def helper(ns, claims, readonly):
    name = "veletta-copy-" + uuid.uuid4().hex[:12]
    volumes, mounts = [], []
    for i, claim in enumerate(claims):
        volume = f"data-{i}"
        volumes.append({"name": volume, "persistentVolumeClaim": {
            "claimName": claim["metadata"]["name"], "readOnly": readonly}})
        mounts.append({"name": volume, "mountPath": f"/data/{i}", "readOnly": readonly})
    pod = {"apiVersion": "v1", "kind": "Pod", "metadata": {"name": name},
           "spec": {"automountServiceAccountToken": False, "restartPolicy": "Never", "terminationGracePeriodSeconds": 1, "volumes": volumes,
                    "containers": [{"name": "copy", "image": "postgres:17", "imagePullPolicy": "IfNotPresent",
                                    "command": ["sleep", "infinity"], "volumeMounts": mounts}]}}
    k("create", "-f", "-", ns=ns, obj=pod)
    return name


def mounts_claim(pod, names):
    return any(v.get("persistentVolumeClaim", {}).get("claimName") in names for v in pod.get("volumes", []))


def copy_volumes(claims, workloads, pid):
    if not claims:
        return
    names = {c["metadata"]["name"] for c in claims}
    with contextlib.ExitStack() as cleanup:
        pods = []
        for ns in (parent, child):
            pod = helper(ns, claims, ns == parent)
            cleanup.callback(k, "delete", "pod", pod, "--ignore-not-found", ns=ns)
            k("wait", "--for=condition=Ready", "pod/" + pod, "--timeout=120s", ns=ns)
            pods.append(pod)
        if pid:
            os.kill(pid, signal.SIGSTOP)
            cleanup.callback(os.kill, pid, signal.SIGCONT)
        for w in workloads:
            spec = w["spec"]
            if not mounts_claim(spec["template"]["spec"], names) and not spec.get("volumeClaimTemplates"):
                continue
            if (w["kind"] not in ("Deployment", "StatefulSet")
                    or spec.get("persistentVolumeClaimRetentionPolicy", {}).get("whenScaled") == "Delete"):
                raise ValueError(f"cannot safely pause {w['kind']}/{w['metadata']['name']}")
            ref = w["kind"] + "/" + w["metadata"]["name"]
            count = spec.get("replicas", 1)
            if count:
                cleanup.callback(k, "scale", ref, f"--replicas={count}", ns=parent)
                k("scale", ref, f"--current-replicas={count}", "--replicas=0", ns=parent)
        for _ in range(120):
            writers = [p for p in items("pods") if p["metadata"]["name"] != pods[0]
                       and p["status"]["phase"] not in ("Failed", "Succeeded") and mounts_claim(p["spec"], names)]
            if not writers:
                break
            time.sleep(1)
        else:
            raise ValueError("source volumes are still mounted by workloads")
        for i, claim in enumerate(claims):
            print("Copying", claim["metadata"]["name"], flush=True)
            tar = ["tar", "--acls", "--xattrs", "--numeric-owner", "-C", f"/data/{i}"]
            with subprocess.Popen(admin + ["-n", parent, "exec", pods[0], "--"] + tar + ["-cf", "-", "."],
                                  stdout=subprocess.PIPE) as src:
                try:
                    subprocess.run(admin + ["-n", child, "exec", "-i", pods[1], "--"] + tar + ["-xpf", "-"],
                                   stdin=src.stdout, check=True)
                finally:
                    src.stdout.close()
                if src.wait():
                    raise ValueError("source tar failed")


def clone_stack(directory, pid):
    workloads = items("deployments,statefulsets,daemonsets")
    if not workloads:
        raise ValueError(f"{parent} has no deployed workloads to fork")
    if items("hpa") or any(not obj["spec"].get("suspend") for obj in items("cronjobs")):
        raise ValueError("active autoscalers or scheduled jobs require explicit fork support")
    if any(not any(c.get("status") == "True" and c["type"] in ("Complete", "Failed")
                   for c in job.get("status", {}).get("conditions", [])) for job in items("jobs")):
        raise ValueError("wait for active jobs to finish before forking")
    claims = items("pvc")
    create_claims(claims)
    manifests, ips = [], {}
    for svc in items("services"):
        spec = svc["spec"]
        if spec.get("type") != "ClusterIP" or spec.get("externalIPs"):
            raise ValueError("fork supports namespace-local ClusterIP services")
        service_name = svc["metadata"]["name"]
        ips[service_name + "." + parent] = service_name + "." + child
        old = spec.get("clusterIP")
        if old != "None":
            spec.pop("clusterIP", None)
            spec.pop("clusterIPs", None)
        svc = clean(svc)
        new = json.loads(k("create", "-f", "-", "-o", "json", obj=svc))["spec"]["clusterIP"]
        if old and old != "None":
            ips[old] = new
        manifests.append(svc)
    for obj in items("configmaps,secrets,serviceaccounts,httproutes,cronjobs"):
        meta = obj["metadata"]
        if (meta["name"] in ("kube-root-ca.crt", "default", "satl-tilt") or
                obj.get("type") == "kubernetes.io/service-account-token"):
            continue
        if obj["kind"] == "ServiceAccount":
            k("create", "-f", "-", obj=clean(obj))
            continue
        if obj["kind"] == "Secret":
            for key, encoded in obj.get("data", {}).items():
                try:
                    value = base64.b64decode(encoded).decode()
                except UnicodeDecodeError:
                    continue
                obj["data"][key] = base64.b64encode(rewrite(value, ips).encode()).decode()
        if obj["kind"] == "HTTPRoute":
            for ref in obj["spec"].get("parentRefs", []):
                if ref.get("sectionName") in (parent, parent + "-sub"):
                    ref["sectionName"] = child + ref["sectionName"][len(parent):]
            for rule in obj["spec"].get("rules", []):
                for ref in rule.get("backendRefs", []):
                    if ref.get("namespace", parent) != parent:
                        raise ValueError("cannot fork a cross-namespace backend")
                    ref.pop("namespace", None)
        manifests.append(clean(obj))
    for w in workloads:
        for volume in w["spec"]["template"]["spec"].get("volumes", []):
            if not set(volume) <= {"name", "persistentVolumeClaim", "configMap", "secret", "emptyDir",
                                   "projected", "downwardAPI"}:
                raise ValueError("unsupported workload volume: " + volume["name"])
    # Keep original workload specs for restoring the parent.
    manifests.extend(clean(copy.deepcopy(w)) for w in workloads)
    manifests = [obj if obj["kind"] == "Secret" else rewrite(obj, ips) for obj in manifests]
    (directory / "stack.yaml").write_text("\n---\n".join(json.dumps(obj, indent=2) for obj in manifests))
    (directory / "resources").write_text("\n".join(w["metadata"]["name"] for w in workloads))
    copy_volumes(claims, workloads, pid)


def main():
    os.umask(0o077)
    if action == "discard":
        discard()
        return
    owner = get("namespace/" + parent)["metadata"].get("labels", {})
    if owner.get("satl.local/project") != parent or owner.get("veletta.local/parent"):
        raise ValueError("source must be a managed root namespace")
    if (platform / (child + ".kubeconfig")).exists() or k("get", "clusterrolebinding", "satl-tilt-" + child,
                                                          "--ignore-not-found", "-o", "name"):
        raise ValueError("destination credentials already exist")
    for entry in get(gateway, gateway_ns)["spec"]["listeners"]:
        if entry["name"] in (child, child + "-sub"):
            raise ValueError("destination gateway listener already exists")
    k("create", "-f", "-", obj={"apiVersion": "v1", "kind": "Namespace", "metadata": {
        "name": child, "labels": {"veletta.local/parent": parent, "satl.local/project": child}}})
    try:
        configure()
        listeners(True)
        clone_stack(Path(options[0]), int(options[1]))
    except BaseException:
        discard()
        raise


def interrupted(*_):
    raise KeyboardInterrupt()


signal.signal(signal.SIGTERM, interrupted)
main()
