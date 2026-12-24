"""One real, free-model dialog on the isolated experiment stack."""
import argparse
import contextlib
import html
import json
import os
import urllib.request
from pathlib import Path

import budget
import lab
import run
import verify_recorded


def scenario_by_id(name):
    for scenario in json.loads((lab.LAB / "scenarios-short.json").read_text()):
        if scenario["id"] == name:
            return scenario
    raise ValueError("expected one scenario ID from scenarios-short.json")


def check_model():
    base, model = budget.validate_settings()
    if budget.RESERVE != 0:
        raise ValueError("CI requires a free model")
    with urllib.request.urlopen(base + "/models", timeout=20) as response:
        models = json.load(response)["data"]
    for entry in models:
        if entry["id"] == model:
            pricing = entry["pricing"]
            if (pricing["prompt"] == pricing["completion"] == "0" and pricing.get("request", "0") == "0"
                    and {"tools", "structured_outputs"} <= set(entry["supported_parameters"])):
                print(f"Verified free model {model} with tools and structured outputs")
                return
    raise ValueError(f"{model} unavailable, no longer free or missing required capabilities")


def failures(result):
    issues = verify_recorded.verify(result)
    if result.get("cleanup_errors"):
        issues.append("cleanup failed: " + ", ".join(result["cleanup_errors"]))
    if not any(call["status"] == 200 for call in result.get("calls") or []):
        issues.append("no successful upstream model call")
    return issues


def run_dialog(scenario):
    lab.fixture("reset-replicas")
    # Keep model output out of the workflow command stream.
    with contextlib.redirect_stdout(None):
        result = run.run(scenario, "C", "final")
    statuses = [call["status"] for call in result.get("calls") or []]
    print("Upstream HTTP statuses:", statuses)
    issues = failures(result)
    with Path(os.environ["GITHUB_STEP_SUMMARY"]).open("a") as summary:
        print(f"## {scenario['id']} · {budget.SETTINGS['model']}\n", file=summary)
        print(f"Upstream HTTP statuses: `{statuses}`\n", file=summary)
        print(html.escape(scenario["expected"]), file=summary)
        for turn in result["turns"]:
            answer = turn["response"].get("answer") or ""
            print(f"\n<pre>{html.escape(turn['input'])}\n\n{html.escape(answer)}</pre>", file=summary)
        for issue in issues:
            print(f"\n* {html.escape(issue)}", file=summary)
    if issues:
        raise SystemExit("Assistant E2E failed. See the job summary.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=["check", "run"])
    args = parser.parse_args()
    selected = scenario_by_id(os.environ["SCENARIO"])
    if args.action == "check":
        check_model()
    else:
        run_dialog(selected)
