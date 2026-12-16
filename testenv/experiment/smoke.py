"""Bounded provider compatibility checks; never prints or persists the API key."""
import json
import sys
import uuid
import budget

key_path = sys.argv[1]
model = budget.MODEL_ALIAS
results = []
(budget.RESULTS / "preflight").mkdir(parents=True, exist_ok=True)

def call(name, messages, **extra):
    budget.start("smoke-" + name + "-" + uuid.uuid4().hex[:8], "smoke", "smoke", seconds=90, max_calls=1)
    payload = dict(model=model, messages=messages, temperature=0, max_tokens=1024)
    payload.update(extra)
    status, body, call_id = budget.invoke(payload, key_path)
    budget.stop()
    data = json.loads(body)
    results.append(dict(name=name, status=status, call_id=call_id, response=data))
    print(name, status, json.dumps(data, ensure_ascii=False)[:1600], flush=True)
    return data


call("plain", [{"role": "user", "content": "Reply only READY."}])
tool = {"type": "function", "function": {"name": "probe_value", "description": "Read the test value.",
        "parameters": {"type": "object", "properties": {}, "additionalProperties": False}}}
messages = [{"role": "user", "content": "Call probe_value and report its result."}]
result = call("tool", messages, tools=[tool])
message = result.get("choices", [{}])[0].get("message", {})
calls = message.get("tool_calls", [])
if calls:
    messages += [message, {"role": "tool", "tool_call_id": calls[0]["id"], "content": '{"value":"probe-7319"}'}]
    call("tool-result", messages, tools=[tool])
# Optional thinking controls are supplied consistently via the local request_options.
# Accepted parameters do not by themselves prove that hidden reasoning is disabled.
(budget.RESULTS / ("preflight/smoke-" + uuid.uuid4().hex[:8] + ".json")).write_text(json.dumps(results, ensure_ascii=False, indent=2))
print(json.dumps(budget.summary(), indent=2))
