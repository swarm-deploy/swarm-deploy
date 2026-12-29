"""Run scenarios against public API; save inputs, history, usage attempts and traces."""
import argparse
import datetime
import json
import subprocess
import time
import urllib.request
import urllib.parse
import uuid
from pathlib import Path
from zoneinfo import ZoneInfo
import budget
import lab

API = "http://127.0.0.1:18080"
DOCKER = ["docker", "--host", "tcp://127.0.0.1:12376"]


def snapshot():
    raw = subprocess.check_output(DOCKER + ["service", "ls", "--format", "{{.Name}}"], text=True)
    names = [name for name in raw.splitlines() if name.startswith("testenv-")]
    return json.loads(subprocess.check_output(DOCKER + ["service", "inspect", *names])) if names else []


def tasks(service="testenv-whoami_whoami"):
    raw = subprocess.check_output(DOCKER + ["service", "ps", "--no-trunc", "--format", "{{json .}}",
                                           service], text=True)
    return [json.loads(line) for line in raw.splitlines()]


def traces(started, ended):
    params = {"query.service_name": "swarm-deploy", "query.operation_name": "assistant.Run", "query.search_depth": "500",
              "query.start_time_min": datetime.datetime.fromtimestamp(started, datetime.timezone.utc).isoformat(),
              "query.start_time_max": datetime.datetime.fromtimestamp(ended, datetime.timezone.utc).isoformat()}
    url = "http://127.0.0.1:17686/api/v3/traces?" + urllib.parse.urlencode(params)
    with urllib.request.urlopen(url, timeout=30) as response:
        return [json.loads(line) for line in response.read().decode().splitlines() if line.strip()]


def request(path, data=None, base=API):
    raw = None if data is None else json.dumps(data).encode()
    req = urllib.request.Request(base + path, data=raw, headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=35) as response:
        return json.load(response)


def stack_request():
    started = time.time()
    start = time.monotonic()
    stacks = request("/api/v1/stacks")["stacks"]
    return {
        "started": started,
        "client_ms": (time.monotonic() - start) * 1000,
        "stacks": len(stacks),
        "synced_services": sum(stack["status"]["synced"] for stack in stacks),
        "out_of_sync_services": sum(stack["status"]["out_of_synced"] for stack in stacks),
    }


def moscow_request_time(started):
    local = datetime.datetime.fromtimestamp(started, ZoneInfo("Europe/Moscow"))
    months = ("января", "февраля", "марта", "апреля", "мая", "июня",
              "июля", "августа", "сентября", "октября", "ноября", "декабря")
    return f"{local.day} {months[local.month - 1]} в {local:%H:%M:%S}"


def cron_runs(service_name, stack_name=""):
    params = {"service_name": service_name}
    if stack_name:
        params["stack_name"] = stack_name
    return request("/api/v1/cron/runs?" + urllib.parse.urlencode(params))


def configured_reasoning_effort():
    config_file = Path(__file__).parent / "swarm-deploy.yaml"
    if not config_file.exists():
        return ""
    for line in config_file.read_text().splitlines():
        stripped = line.strip()
        if stripped.startswith("reasoningEffort:"):
            return stripped.split(":", 1)[1].strip().strip('"').strip("'")
    return ""


def observed_bot_exits(calls, exit_ids):
    seen = set()
    for call in calls:
        if not call.get("request_file"):
            continue
        payload = json.loads((budget.RESULTS / call["request_file"]).read_text())
        for message in payload.get("messages", []):
            if message.get("role") == "tool":
                seen.update(event_id for event_id in exit_ids if event_id in message.get("content", ""))
    return sorted(seen)


def run(scenario, variant, stage):
    budget.validate_reasoning_compatibility(configured_reasoning_effort())
    run_id = variant + "-" + scenario["id"] + "-" + uuid.uuid4().hex[:8]
    with budget.connect() as db:
        budget.ensure_budget(db, stage)  # Stop before touching fixtures when exhausted.
    fixture = scenario.get("fixture")
    started = time.time()
    chat_id = ""
    output = dict(run_id=run_id, variant=variant, scenario=scenario, started=started,
                  turns=[], before=[], artifacts=[], fixture_evidence=None)
    fixture_attempted = False
    lease_attempted = False
    try:
        if fixture:
            # Activation can fail after modifying the environment.
            fixture_attempted = True
            try:
                output["fixture_evidence"] = lab.fixture(fixture)
            except TimeoutError:
                output["environment_blocked"] = True
                raise
        if scenario.get("reset_replicas") or scenario["id"] in ("12-confirm", "14-clarify", "15-read-only"):
            lab.fixture("reset-replicas")
        lease_attempted = True
        budget.start(run_id, stage, variant, seconds=300, max_calls=24)
        output["harness_commit"] = subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=lab.ROOT, text=True).strip()
        manifest = Path(__file__).parent / "bin" / (variant + ".json")
        output["binary"] = json.loads(manifest.read_text()) if manifest.exists() else {}
        output["commit"] = output["binary"].get("source_commit") or output["harness_commit"]
        output["before"] = snapshot()
        if scenario.get("verify_cron_run"):
            output["cron_runs_before"] = cron_runs(
                scenario.get("cron_service", "testenv-cron_backup"),
                scenario.get("cron_stack", "testenv-cron"),
            )
        replace_time = scenario.get("replace_stack_request_time")
        if replace_time or scenario.get("verify_stacks"):
            output["stack_request"] = stack_request()
            if replace_time:
                time.sleep(6)  # Allow the control GET to reach the trace backend.
        for message in scenario["messages"]:
            if replace_time:
                message = message.replace(replace_time, moscow_request_time(output["stack_request"]["started"]))
            data = {"message": message, "wait_timeout_ms": 30000, "read_only": scenario.get("read_only", False)}
            if chat_id:
                data["conversation_id"] = chat_id
            elif scenario.get("attach_fixture_alert"):
                alert_id, = output["fixture_evidence"]["alert_ids"]
                data["context"] = [{"type": "alert", "params": {"alert_id": alert_id}}]
            response = request("/api/v1/assistant/chat", data)
            chat_id = response["conversation_id"]
            while response["status"] == "in_progress" and time.time() - started < 300:
                response = request("/api/v1/assistant/chat", {"conversation_id": chat_id,
                                   "request_id": response["request_id"], "wait_timeout_ms": 30000})
            output["turns"].append({"input": message, "response": response, "state_after": snapshot()})
            for artifact in response.get("artifacts", []):
                if artifact["type"] == "postmortem":
                    output["artifacts"].append(request("/api/v1/assistant/postmortems/" + artifact["id"]))
            print(variant, scenario["id"], response["status"], response.get("answer", response.get("error_message", ""))[:700], flush=True)
            if time.time() - started >= 300:
                break
        output["history"] = request("/api/v1/assistant/chats/" + chat_id)
    except Exception as error:
        output["runner_error"] = type(error).__name__
    finally:
        # Each cleanup/diagnostic step is independent. Preserve the primary
        # error and never let failed diagnostics prevent lease/fixture cleanup.
        def finish(name, action):
            try:
                return action()
            except Exception as error:
                output.setdefault("cleanup_errors", {})[name] = type(error).__name__
                return None

        if lease_attempted:
            finish("budget_stop", budget.stop)
        if fixture_attempted:
            finish("fixture_restore", lambda: lab.fixture(fixture, restore=True))
        output["duration_seconds"] = time.time() - started
        if scenario.get("verify_replicas") or scenario.get("verify_cron_run") or scenario["id"] in ("12-confirm", "14-clarify"):
            time.sleep(5)
        output["tasks_after"] = finish("tasks_after", lambda: tasks(scenario.get("task_service", "testenv-whoami_whoami")))
        if scenario.get("verify_cron_run"):
            output["cron_runs_after"] = finish(
                "cron_runs_after",
                lambda: cron_runs(
                    scenario.get("cron_service", "testenv-cron_backup"),
                    scenario.get("cron_stack", "testenv-cron"),
                ),
            )

        def read_calls():
            with budget.connect() as db:
                return [dict(row) for row in db.execute("SELECT * FROM calls WHERE scenario=? ORDER BY started", (run_id,))]

        output["calls"] = finish("calls", read_calls)
        exits = (output.get("fixture_evidence") or {}).get("bot_exits")
        if exits:
            output["observed_bot_exits"] = finish("bot_exits", lambda: observed_bot_exits(output["calls"], exits))

        def read_traces():
            time.sleep(6)  # OTLP batch delivery, not model latency.
            return traces(started, time.time())

        output["jaeger"] = finish("jaeger", read_traces)
        (budget.RESULTS / (run_id + ".json")).write_text(json.dumps(output, ensure_ascii=False, indent=2))
    return output


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--variant", required=True)
    parser.add_argument("--stage", default="A", choices=budget.STAGES)
    parser.add_argument("--ids", required=True)
    parser.add_argument("--suite", type=Path, default=Path(__file__).parent / "scenarios.json")
    args = parser.parse_args()
    scenarios = json.loads(args.suite.read_text())
    wanted = set(args.ids.split(","))
    if args.ids != "all" and not wanted.issubset({s["id"] for s in scenarios}):
        parser.error("unknown scenario ID")
    for scenario in scenarios:
        if args.ids == "all" or scenario["id"] in args.ids.split(","):
            run(scenario, args.variant, args.stage)
    print(json.dumps(budget.summary(), indent=2))
