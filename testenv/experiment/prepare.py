"""Create two real GitOps revisions and verify Journal events/metrics (no LLM)."""
import collections
import datetime
import json
import time
import urllib.parse
from pathlib import Path
import lab
from run import request

lab.guard()
started = datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(minutes=1)
manifest = lab.ROOT / "testenv/gitops/whoami.yaml"
original = manifest.read_text()
try:
    for revision in ("revision-1", "revision-2"):
        manifest.write_text(original.replace("revision-2", revision))
        lab.seed()
        for attempt in range(90):
            try:
                import subprocess
                raw = subprocess.check_output(lab.INNER + ["service", "inspect", "testenv-whoami_whoami"], text=True)
                service = json.loads(raw)[0]
                env = service["Spec"]["TaskTemplate"]["ContainerSpec"].get("Env", [])
                deployments = request("/api/v1/deployments?stack=testenv-whoami")
                latest = deployments.get("deployments", [{}])[0]
                if "EXPERIMENT_REV=" + revision in env and latest.get("status") == "succeeded":
                    break
            except Exception:
                pass
            time.sleep(2)
        else:
            raise RuntimeError("GitOps fixture did not converge")
finally:
    manifest.write_text(original)

evidence = lab.LAB / "results/preflight"
evidence.mkdir(parents=True, exist_ok=True)
for _ in range(30):
    query = urllib.parse.urlencode({"from": started.isoformat(), "limit": 1000,
                                   "service_name": "testenv-whoami_whoami", "object_type": "container"})
    events = request("/api/v1/cluster/events?" + query)
    metrics = request("/api/v1/swarm/services/testenv-whoami_whoami/resource-profile?window=1h")
    if any(e.get("service_name") == "testenv-whoami_whoami" and e["action"] == "start"
           for e in events.get("events", [])) and metrics.get("observed_containers", 0) > 0:
        break
    time.sleep(2)
else:
    raise RuntimeError("No delivered container events or resource metrics")
assert metrics["usage"]["mem_max_mb"] > 0
for name, data in {"cluster": request("/api/v1/cluster"), "events": events,
                   "metrics": metrics, "deployments": request("/api/v1/deployments")}.items():
    (evidence / (name + ".json")).write_text(json.dumps(data, ensure_ascii=False, indent=2))
print("Real events:", dict(collections.Counter(e["object_type"] for e in events["events"])))
print("Observed containers:", metrics["observed_containers"], "memory MiB:", metrics["usage"]["mem_max_mb"])

cron_query = urllib.parse.urlencode({"service_name": "testenv-cron_backup", "stack_name": "testenv-cron"})
for _ in range(30):
    try:
        subprocess.check_output(lab.INNER + ["service", "inspect", "testenv-cron_backup"], text=True)
        cron_runs = request("/api/v1/cron/runs?" + cron_query)
        if cron_runs.get("last_reconcile_at"):
            break
    except Exception:
        pass
    time.sleep(2)
else:
    raise RuntimeError("Cron Controller fixture testenv-cron_backup did not reconcile")
(evidence / "cron.json").write_text(json.dumps(cron_runs, ensure_ascii=False, indent=2))
print("Cron Controller reconciled:", cron_runs["last_reconcile_at"])
