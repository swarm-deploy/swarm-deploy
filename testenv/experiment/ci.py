"""Run the assistant regression suite on the isolated experiment stack."""
import contextlib
import html
import json
import os
import tempfile
import threading
from http.server import ThreadingHTTPServer
from pathlib import Path

import budget
import lab
import run
import verify_recorded


def failures(result):
    issues = verify_recorded.verify(result)
    if result.get("cleanup_errors"):
        issues.append("cleanup failed: " + ", ".join(result["cleanup_errors"]))
    calls = result.get("calls") or []
    if not calls:
        issues.append("no upstream model call")
    elif any(call["status"] != 200 for call in calls):
        issues.append("upstream model request failed")
    return issues


def run_suite(scenarios, summary):
    if not scenarios:
        raise SystemExit("Empty assistant E2E suite")
    for index, scenario in enumerate(scenarios, 1):
        name = scenario["id"]
        print(f"[{index}/{len(scenarios)}] {name}", flush=True)
        lab.wait_http_ready()
        if not scenario.get("reset_replicas"):
            lab.fixture("reset-replicas")
        # Keep model output out of the workflow command stream.
        with contextlib.redirect_stdout(None):
            result = run.run(scenario, "C", "final")
        issues = failures(result)
        statuses = [call["status"] for call in result.get("calls") or []]
        outcome = "FAIL" if issues else "PASS"
        print(outcome, name, "upstream HTTP statuses:", statuses, flush=True)
        print(f"**{outcome}** `{name}` · HTTP `{statuses}`\n", file=summary)
        for issue in issues:
            print(f"- {html.escape(issue)}", file=summary)
        print("\n<details><summary>Dialog</summary>\n", file=summary)
        print(html.escape(scenario["expected"]), file=summary)
        for turn in result["turns"]:
            answer = turn["response"].get("answer") or ""
            print(f"\n<pre>{html.escape(turn['input'])}\n\n{html.escape(answer[:3000])}</pre>", file=summary)
        print("\n</details>\n", file=summary, flush=True)
        if issues:
            raise SystemExit(f"{name} failed. See the job summary.")


def main():
    key = os.environ.pop("LLM_API_KEY", "").strip()
    if not key or not budget.CI_MODEL:
        raise SystemExit("LLM API key and model ID are required")
    budget.validate_settings()
    scenarios = json.loads((lab.LAB / "scenarios-short.json").read_text())
    with tempfile.NamedTemporaryFile() as secret, ThreadingHTTPServer((os.environ["GATEWAY"], 18090), budget.Handler) as server:
        secret.write(key.encode())
        secret.flush()
        server.key_path = secret.name
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            with Path(os.environ["GITHUB_STEP_SUMMARY"]).open("a") as summary:
                run_suite(scenarios, summary)
        finally:
            server.shutdown()


if __name__ == "__main__":
    main()
