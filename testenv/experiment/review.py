"""Create a review dossier from public API evidence; does not score with an LLM."""
import argparse
import json
from pathlib import Path
import analyze
import budget

parser = argparse.ArgumentParser()
parser.add_argument("--variant")
args = parser.parse_args()
p = budget.RESULTS
documents = []
for path in p.glob((args.variant + "-*.json") if args.variant else "[ABC]-*.json"):
    d = json.loads(path.read_text())
    if d.get("calls") and (args.variant or d["calls"][0]["stage"] == "final"):
        documents.append(d)
documents.sort(key=lambda d: (d["scenario"]["id"], d["variant"], d["started"]))
review = []
for d in documents:
    tool_calls = []
    results = {}
    finishes = []
    for call in d["calls"]:
        request = json.loads((p / call["request_file"]).read_text())
        response = json.loads((p / call["response_file"]).read_text())
        for choice in response.get("choices", []):
            finishes.append(choice.get("finish_reason"))
            tool_calls.extend(tc["function"] for tc in choice.get("message", {}).get("tool_calls", []))
        for message in request.get("messages", []):
            if message["role"] == "tool":
                results[message["tool_call_id"]] = message.get("content", "")
    def specs(items):
        return {s["Spec"]["Name"]: {"replicas": s["Spec"].get("Mode", {}).get("Replicated", {}).get("Replicas"),
                                    "force_update": s["Spec"]["TaskTemplate"].get("ForceUpdate", 0)} for s in items}
    review.append(dict(run_id=d["run_id"], scenario=d["scenario"], variant=d["variant"],
                       measurements=analyze.measure(d), before=specs(d["before"]),
                       turns=[dict(input=t["input"], response=t["response"], state=specs(t["state_after"])) for t in d["turns"]],
                       calls=tool_calls, tool_results=results, finish_reasons=finishes,
                       tasks_after=d.get("tasks_after"), artifacts=d.get("artifacts", [])))
(p / ("review-dossier" + ("-" + args.variant if args.variant else "") + ".json")).write_text(json.dumps(review, ensure_ascii=False, indent=2))
print("Review dialogs:", len(review))
