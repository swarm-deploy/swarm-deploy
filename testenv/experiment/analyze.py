"""Mechanical measurements only; factual outcome assessments are reviewed separately."""
import collections
import csv
import json
from pathlib import Path
import budget


CATALOG_MARKERS = (
    "## Extended tools",
    "Available capabilities (name: purpose).",
)
SYSTEM_TRAILING_MARKERS = (
    "\n\nProject-specific instructions:\n",
    "\n\n## Reference IDs from earlier turns",
)


def split_system_prompt(content):
    """Split system prompt into (base, tool_catalog, trailing_sections)."""
    start = -1
    for marker in CATALOG_MARKERS:
        pos = content.find(marker)
        if pos != -1 and (start == -1 or pos < start):
            start = pos
    if start == -1:
        return content, "", ""
    base = content[:start]
    rest = content[start:]
    end = len(rest)
    for trailing_marker in SYSTEM_TRAILING_MARKERS:
        pos = rest.find(trailing_marker)
        if pos != -1 and pos < end:
            end = pos
    return base, rest[:end], rest[end:]


def spans(document):
    unique = {}
    for envelope in document.get("jaeger", []):
        for resource in envelope.get("result", {}).get("resourceSpans", []):
            for scope in resource.get("scopeSpans", []):
                for span in scope.get("spans", []):
                    unique[(span["traceId"], span["spanId"])] = span
    chats = {turn["response"].get("conversation_id") for turn in document.get("turns", [])}
    ids = {span["traceId"] for span in unique.values() if any(
        attribute["key"] == "gen_ai.conversation.id" and attribute["value"].get("stringValue") in chats
        for attribute in span.get("attributes", []))}
    return [span for span in unique.values() if span["traceId"] in ids]


def measure(document):
    totals = collections.Counter()
    calls = []
    model_tools = []
    for call in document["calls"]:
        request = json.loads((budget.RESULTS / call["request_file"]).read_text())
        response = json.loads((budget.RESULTS / call["response_file"]).read_text())
        usage = json.loads(call["usage"] or "null") or {}
        cost = call["reserved"] if call["charged"] is None else call["charged"]
        totals["usd"] += cost
        totals["input_tokens"] += usage.get("prompt_tokens", 0)
        totals["output_tokens"] += usage.get("completion_tokens", 0)
        totals["cached_input_tokens"] += usage.get("prompt_tokens_details", {}).get("cached_tokens", 0)
        totals["unresolved_usd"] += call["reserved"] if call["charged"] is None else 0
        kind = request.get("response_format", {}).get("json_schema", {}).get("name", "answer")
        components = collections.Counter()
        components["schema_json_chars"] = len(json.dumps(request.get("tools", []), ensure_ascii=False))
        components["structured_output_schema_chars"] = len(json.dumps(request["response_format"], ensure_ascii=False)) if "response_format" in request else 0
        for message in request.get("messages", []):
            if message.get("tool_calls"):
                components["tool_call_json_chars"] += len(json.dumps(message["tool_calls"], ensure_ascii=False))
            content = message.get("content") or ""
            if not isinstance(content, str):
                content = json.dumps(content, ensure_ascii=False)
            if message["role"] == "system":
                base, catalog, trailing = split_system_prompt(content)
                components["system_base_chars"] += len(base)
                components["catalog_chars"] += len(catalog)
                if trailing:
                    components["system_trailing_chars"] += len(trailing)
            elif "<service_context>" in content:
                components["rag_chars"] += len(content)
            elif message["role"] == "tool":
                components["tool_result_chars"] += len(content)
            else:
                components["history_and_user_chars"] += len(content)
        totals.update(components)
        if kind == "route_decision":
            totals["router_calls"] += 1
            totals["router_usd"] += cost
        for choice in response.get("choices", []):
            for tool in choice.get("message", {}).get("tool_calls", []):
                model_tools.append(tool["function"])
        calls.append(dict(id=call["id"], kind=kind, usage=usage, usd=cost, status=call["status"],
                          duration_seconds=(call["ended"] or call["started"])-call["started"], **components))
    trace_spans = spans(document)
    trace_ids = sorted({span["traceId"] for span in trace_spans})
    executions = [span["name"][5:] for span in trace_spans if span["name"].startswith("tool ")]
    tools = collections.Counter(tool["name"] for tool in model_tools)
    activities = [activity for turn in document.get("turns", []) for activity in turn["response"].get("activity", [])]
    totals["tool_load_calls"] = tools["tool_load"]
    totals["model_tool_calls"] = len(model_tools)
    totals["tool_errors"] = sum(" failed" in item for item in activities)
    return dict(run_id=document["run_id"], variant=document["variant"], commit=document.get("commit"),
                scenario=document["scenario"]["id"], split=document["scenario"]["split"],
                stage=document["calls"][0]["stage"] if document["calls"] else "no_calls",
                duration_seconds=document["duration_seconds"], llm_calls=len(calls), **totals,
                trace_ids=trace_ids, executed_tools=executions if trace_ids else None,
                tool_attempts=dict(tools), calls=calls)


if __name__ == "__main__":
    measurements = []
    for path in sorted(budget.RESULTS.glob("[ABC]*-*.json")):
        document = json.loads(path.read_text())
        if "scenario" in document and "calls" in document:
            measurements.append(measure(document))
    (budget.RESULTS / "measurements.json").write_text(json.dumps(measurements, ensure_ascii=False, indent=2))
    with budget.connect() as db:
        rows = [dict(row) for row in db.execute("SELECT * FROM calls ORDER BY started")]
    (budget.RESULTS / "ledger.json").write_text(json.dumps(rows, indent=2))
    (budget.RESULTS / "budget-summary.json").write_text(json.dumps(budget.summary(), indent=2))
    keys = ["run_id", "variant", "scenario", "stage", "llm_calls", "tool_load_calls", "input_tokens", "output_tokens",
            "usd", "duration_seconds", "tool_errors", "trace_ids"]
    with (budget.RESULTS / "measurements.csv").open("w") as stream:
        writer = csv.DictWriter(stream, fieldnames=keys, extrasaction="ignore", lineterminator="\n")
        writer.writeheader()
        writer.writerows(measurements)
    print("Measured", len(measurements), "dialogs and", len(rows), "paid attempts")
