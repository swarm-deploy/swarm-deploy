"""Manage only the explicitly named isolated experiment daemon and its fixtures."""
import argparse
import datetime
import io
import hashlib
import json
import os
from pathlib import Path
import subprocess
import shutil
import tarfile
import tempfile
import time
import urllib.parse
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
LAB = ROOT / "testenv/experiment"
RESULTS = Path(os.environ.get("EXPERIMENT_RESULTS", LAB / "results"))
NAME = "tool-load-20261209-dind"
INNER = ["docker", "--host", "tcp://127.0.0.1:12376"]
OUTER = ["docker", "--host", "unix:///var/run/docker.sock"]
COMPOSE = OUTER + ["exec", NAME, "docker", "compose", "--project-name", "tool-load-20261209"]
for path in ["compose.yaml", "compose.journal.yaml", "experiment/compose.yaml", "experiment/compose.assistant.yaml"]:
    COMPOSE += ["-f", "/workspace/testenv/" + path]


def command(args, **kwargs):
    return subprocess.run(args, check=True, **kwargs)


def guard():
    result = subprocess.check_output(OUTER + ["inspect", NAME, "--format", '{{index .Config.Labels "swarm-deploy.experiment"}}'], text=True).strip()
    if result != "tool-load-20261209":
        raise RuntimeError("refusing to use an unlabelled daemon")


def upload():
    # Docker daemons with PrivateTmp cannot bind the caller's /tmp worktree.
    # Exclude artifacts and credentials; the application only receives a dummy key.
    (LAB / "gate-token").write_text("local-budget-gateway-placeholder")
    archive = io.BytesIO()
    with tarfile.open(fileobj=archive, mode="w") as tar:
        def filter_member(member):
            parts = Path(member.name).parts
            if ("results" in parts or "artifacts" in parts or "__pycache__" in parts or any(part.endswith(".local.json") for part in parts)) or any("token" in p and p != "gate-token" for p in parts):
                return None
            return member
        tar.add(ROOT / "testenv", arcname="testenv", filter=filter_member)
    command(OUTER + ["exec", NAME, "mkdir", "-p", "/workspace"])
    command(OUTER + ["cp", "-", NAME + ":/workspace"], input=archive.getvalue())


def seed():
    command(["make", "-C", str(ROOT / "testenv"), "seed-git"])
    command(OUTER + ["cp", str(ROOT / "testenv/.gitops.git") + "/.", NAME + ":/workspace/testenv/.gitops.git/"])


def switch(variant):
    guard()
    command(INNER + ["stop", "--time", "5", "tool-load-20261209-swarm-deploy-1"], stdout=subprocess.DEVNULL)
    command(OUTER + ["cp", str(LAB / "bin" / ("swarm-deploy-" + variant)), NAME + ":/workspace/testenv/experiment/bin/swarm-deploy"])
    command(INNER + ["start", "tool-load-20261209-swarm-deploy-1"], stdout=subprocess.DEVNULL)
    RESULTS.mkdir(parents=True, exist_ok=True)
    (RESULTS / "active-variant").write_text(variant)
    time.sleep(2)


def build(variant, with_ui=False):
    (LAB / "bin").mkdir(exist_ok=True)
    if variant != "C":
        raise ValueError("only the current assistant build is supported")
    ref = "HEAD"
    commit = subprocess.check_output(["git", "rev-parse", ref], cwd=ROOT, text=True).strip()
    binary = LAB / "bin" / ("swarm-deploy-" + variant)
    env = dict(os.environ, GOCACHE="/tmp/swarm-layout-gocache", CGO_ENABLED="0")
    with tempfile.TemporaryDirectory(prefix="tool-load-source-") as temp:
        archive = subprocess.check_output(["git", "archive", commit], cwd=ROOT)
        with tarfile.open(fileobj=io.BytesIO(archive)) as tar:
            tar.extractall(temp, filter="data")
        dist = Path(temp) / "ui/dist"
        if with_ui:
            if not (ROOT / "ui/dist/assets").is_dir():
                raise RuntimeError("run npm run build in ui/ before --ui")
            shutil.copytree(ROOT / "ui/dist", dist, dirs_exist_ok=True)
        else:
            dist.mkdir(exist_ok=True)
            (dist / "index.html").write_text("Assistant API experiment; UI bundle not built.")
        command(["go", "build", "-buildvcs=false", "-o", str(binary), "./cmd/swarm-deploy"], cwd=temp, env=env)
    (LAB / "bin" / (variant + ".json")).write_text(json.dumps({
        "source_commit": commit, "sha256": hashlib.sha256(binary.read_bytes()).hexdigest(), "tags": [],
        "ui": with_ui}))


def fixture(name, restore=False):
    guard()
    RESULTS.mkdir(parents=True, exist_ok=True)
    container = {"git-stopped": "git", "journal-stopped": "node-journal"}.get(name)
    if container:
        command(INNER + ["start" if restore else "stop", "tool-load-20261209-" + container + "-1"], stdout=subprocess.DEVNULL)
        if name == "git-stopped" and not restore:
            try:
                return wait_git_failure_alert()
            except TimeoutError:
                command(INNER + ["start", "tool-load-20261209-git-1"], stdout=subprocess.DEVNULL)
                raise
        time.sleep(12 if name == "git-stopped" else 2)
    elif name in ("allowlist", "spec-allowlist"):
        text = (LAB / "swarm-deploy.yaml").read_text()
        if not restore:
            allowed = "service_list, service_spec_get" if name == "spec-allowlist" else "service_list"
            text = text.replace("assistant:\n", "assistant:\n  tools: [" + allowed + "]\n")
        path = RESULTS / "active-config.yaml"
        path.write_text(text)
        command(OUTER + ["cp", str(path), NAME + ":/workspace/testenv/experiment/swarm-deploy.yaml"])
        command(INNER + ["restart", "--time", "5", "tool-load-20261209-swarm-deploy-1"], stdout=subprocess.DEVNULL)
        time.sleep(2)
    elif name == "node-disconnect-history":
        return seed_incident_fixture("node_disconnected", restore)
    elif name == "messenger-bot-exits":
        return messenger_fixture(restore)
    elif name == "reset-replicas":
        for service in ("testenv-whoami_whoami", "testenv-other_whoami"):
            replicas = subprocess.check_output(INNER + ["service", "inspect", service,
                                               "--format", "{{.Spec.Mode.Replicated.Replicas}}"], text=True).strip()
            if replicas != "1":
                command(INNER + ["service", "scale", "--detach", service + "=1"], stdout=subprocess.DEVNULL)
                time.sleep(5)


def wait_http_ready():
    started = time.time()
    while time.time() - started < 30:
        try:
            with urllib.request.urlopen('http://127.0.0.1:18080/api/v1/alerts?limit=1', timeout=3) as response:
                if response.status == 200:
                    return
        except Exception:
            pass
        time.sleep(1)
    raise TimeoutError('swarm-deploy HTTP API did not become ready after fixture update')


BOT_SERVICE = "testenv-infra_assistant-telegram-bot"
BOT_LABEL = "swarm-deploy.experiment.fixture=messenger-bot-exits"


def messenger_fixture(restore):
    if restore:
        try:
            return seed_incident_fixture("messenger_unavailable", True)
        finally:
            ids = subprocess.check_output(INNER + ["service", "ls", "-q", "--filter", "label=" + BOT_LABEL],
                                          text=True).split()
            if ids:
                command(INNER + ["service", "rm", *ids], stdout=subprocess.DEVNULL)

    wait_http_ready()
    since = datetime.datetime.now(datetime.timezone.utc).isoformat()
    command(INNER + ["service", "create", "--detach", "--no-resolve-image", "--name", BOT_SERVICE,
                     "--label", BOT_LABEL, "--container-label", "com.docker.stack.namespace=testenv-infra",
                     "--restart-condition", "on-failure", "--restart-delay", "2s", "--restart-max-attempts", "3",
                     "alpine:3.21", "sh", "-c", "exit 1"], stdout=subprocess.DEVNULL)
    query = urllib.parse.urlencode({"from": since, "service_name": BOT_SERVICE, "object_type": "container"})
    for _ in range(30):
        with urllib.request.urlopen("http://127.0.0.1:18080/api/v1/cluster/events?" + query, timeout=5) as response:
            events = json.load(response).get("events", [])
        exits = [e for e in events if e.get("service_name") == BOT_SERVICE and e.get("action") == "die"
                 and e.get("exit_code") == 1 and e.get("container_id")]
        if len({e["container_id"] for e in exits}) >= 2:
            opened = min(e["occurred_at"] for e in exits)
            evidence = seed_incident_fixture("messenger_unavailable", False, opened)
            evidence["bot_exits"] = [e["id"] for e in exits]
            return evidence
        time.sleep(2)
    raise TimeoutError("Node Journal did not record two distinct bot containers exiting with code 1")


def seed_incident_fixture(kind, restore, opened_at=None):
    container = "tool-load-20261209-swarm-deploy-1"
    db_in_container = container + ":/etc/swarm-deploy/.swarm-deploy/swarm-deploy.sqlite"
    command(INNER + ["stop", "--time", "5", container], stdout=subprocess.DEVNULL)
    evidence = None
    try:
        with tempfile.TemporaryDirectory(prefix="incident-fixture-") as temp:
            local_db = Path(temp) / "swarm-deploy.sqlite"
            command(INNER + ["cp", db_in_container, str(local_db)])
            action = "cleanup" if restore else "seed"
            cmd = ["go", "run", "./testenv/experiment/seednodeincident",
                   "-action", action, "-data-dir", temp, "-journal-endpoint", "127.0.0.1:19090"]
            if kind == "messenger_unavailable":
                cmd.append("-messenger")
                if not restore:
                    cmd.extend(["-opened-at", opened_at])
            output = subprocess.check_output(cmd, cwd=ROOT, text=True).strip()
            if not restore and output:
                evidence = json.loads(output)
            command(INNER + ["cp", str(local_db), db_in_container])
    finally:
        command(INNER + ["start", container], stdout=subprocess.DEVNULL)
    wait_http_ready()
    if not restore:
        with urllib.request.urlopen(
            'http://127.0.0.1:18080/api/v1/alerts?status=resolved&limit=100',
            timeout=5,
        ) as response:
            data = json.load(response)
        expected = set((evidence or {}).get("alert_ids", []))
        found = {item["id"] for item in data.get("alerts", []) if item["kind"] == kind}
        if not expected or not expected.issubset(found):
            raise TimeoutError(f"Seeded {kind} alerts were not visible via API")
    return evidence


def wait_git_failure_alert():
    started = time.time()
    while time.time() - started < 90:
        with urllib.request.urlopen('http://127.0.0.1:18080/api/v1/alerts?status=open&limit=1000', timeout=5) as response:
            data = json.load(response)
        matches = [a for a in data['alerts'] if a['kind'] == 'git_repository_unavailable' and a.get('errorCode')]
        if matches:
            evidence = {'wait_seconds': time.time() - started, 'alerts': matches}
            path = RESULTS / ('fixture-git-ready-' + str(time.time_ns()) + '.json')
            path.write_text(json.dumps(evidence, ensure_ascii=False, indent=2)+'\n')
            return {'evidence_file': path.name, 'wait_seconds': evidence['wait_seconds']}
        time.sleep(2)
    raise TimeoutError('Git failure alert was not delivered before the scenario')


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=["up", "switch", "seed", "fixture", "build"])
    parser.add_argument("value", nargs="?", default="C")
    parser.add_argument("--restore", action="store_true")
    parser.add_argument("--ui", action="store_true", help="embed the locally built UI")
    args = parser.parse_args()
    if args.action == "build":
        build(args.value, args.ui)
    elif args.action == "up":
        exists = subprocess.run(OUTER + ["inspect", NAME], capture_output=True).returncode == 0
        if not exists:
            command(OUTER + ["run", "--detach", "--privileged", "--name", NAME,
                     "--label", "swarm-deploy.experiment=tool-load-20261209", "--memory=6g", "--cpus=4",
                     "-e", "DOCKER_TLS_CERTDIR=", "-p", "127.0.0.1:12376:2375",
                     "-p", "127.0.0.1:18080:8080", "-p", "127.0.0.1:18082:8082",
                     "-p", "127.0.0.1:17686:16686", "-p", "127.0.0.1:19090:9090",
                     "-v", "tool-load-20261209-docker:/var/lib/docker", "docker:29-dind"], stdout=subprocess.DEVNULL)
        guard()
        command(OUTER + ["start", NAME], stdout=subprocess.DEVNULL)
        RESULTS.mkdir(parents=True, exist_ok=True)
        if not (LAB / "bin/swarm-deploy").exists():
            shutil.copyfile(LAB / "bin/swarm-deploy-C", LAB / "bin/swarm-deploy")
            (LAB / "bin/swarm-deploy").chmod(0o755)
        for _ in range(30):
            if subprocess.run(INNER + ["info"], capture_output=True).returncode == 0:
                break
            time.sleep(1)
        state = subprocess.check_output(INNER + ["info", "--format", "{{.Swarm.LocalNodeState}}"], text=True).strip()
        if state == "inactive":
            command(INNER + ["swarm", "init"], stdout=subprocess.DEVNULL)
        elif state != "active":
            raise RuntimeError("unexpected isolated Swarm state")
        command(["make", "-C", str(ROOT / "testenv"), "seed-git"])
        upload()
        command(COMPOSE + ["up", "--detach"])
    else:
        guard()
        if args.action == "seed": seed()
        elif args.action == "switch": switch(args.value)
        else: fixture(args.value, args.restore)
