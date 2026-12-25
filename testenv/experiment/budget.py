"""Experiment-only HTTP gate: durable reservation before every upstream attempt.

Only this process reads the model API key. All application model traffic uses this
gate; embeddings and unleased/background calls are rejected before network I/O.
Rates and a documented maximum billable token bound are supplied locally.
"""
import argparse
import json
import os
import sqlite3
import time
import urllib.error
import urllib.request
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

ROOT = Path(__file__).parent
RESULTS = Path(os.environ.get("EXPERIMENT_RESULTS", ROOT / "results"))
DB = RESULTS / "budget.sqlite"
CONFIG_PATH = Path(os.environ.get("EXPERIMENT_MODEL_CONFIG", ROOT / ".model.local.json"))
CI_MODEL = os.environ.get("EXPERIMENT_CI_MODEL")
if CI_MODEL is not None:
    # CI limits attempts and tokens only. Pricing is provider-specific.
    SETTINGS = dict(base_url=os.environ.pop("LLM_API_ENDPOINT", "").strip(), model=CI_MODEL.strip(),
                    max_billable_output_tokens=4096)
    INPUT_PRICE = OUTPUT_PRICE = RESERVE = 0
else:
    SETTINGS = json.loads(CONFIG_PATH.read_text()) if CONFIG_PATH.exists() else {}
    INPUT_PRICE = SETTINGS.get("input_usd_per_million", 0.15) / 1_000_000
    OUTPUT_PRICE = SETTINGS.get("output_usd_per_million", 0.60) / 1_000_000
    RESERVE = SETTINGS.get("attempt_reserve_usd", 0.05)
STAGES = {"smoke": 1, "A": 3, "iterate": 8, "final": 6, "reserve": 2}
MODEL_ALIAS = "experiment-model"
DEFAULT_MAX_OUTPUT_TOKENS = 4096
POSTMORTEM_REASONING_MIN_OUTPUT_TOKENS = 4096


def max_output_tokens():
    billable = SETTINGS.get("max_billable_output_tokens")
    if type(billable) is not int or billable < 2048:
        raise ValueError("documented billable token bounds are required")
    configured = SETTINGS.get("max_output_tokens", min(DEFAULT_MAX_OUTPUT_TOKENS, billable))
    if type(configured) is not int or not 1 <= configured <= billable:
        raise ValueError("max_output_tokens must be between 1 and max_billable_output_tokens")
    return configured


def validate_reasoning_compatibility(reasoning_effort):
    effort = str(reasoning_effort or "").strip()
    if not effort:
        return
    validate_settings()
    limit = max_output_tokens()
    if limit < POSTMORTEM_REASONING_MIN_OUTPUT_TOKENS:
        raise ValueError(
            f"reasoningEffort={effort!r} requires at least {POSTMORTEM_REASONING_MIN_OUTPUT_TOKENS} "
            f"output tokens for postmortem generation, but experiment gate allows at most {limit}"
        )


def validate_settings():
    import math
    from urllib.parse import urlparse
    if not SETTINGS:
        raise ValueError("local model configuration is required")
    base = urlparse(SETTINGS["base_url"])
    if base.scheme != "https" or not base.hostname or base.username or base.password or base.query or base.fragment:
        raise ValueError("upstream must be an HTTPS URL without embedded credentials")
    if CI_MODEL is not None:
        if not SETTINGS["model"]:
            raise ValueError("model ID is required")
        return SETTINGS["base_url"].rstrip("/"), SETTINGS["model"]
    if not SETTINGS.get("model") or not SETTINGS.get("price_verified_at"):
        raise ValueError("model and verified regional pricing date are required")
    if any(not isinstance(n, (int, float)) or not math.isfinite(n) or n <= 0
           for n in (INPUT_PRICE, OUTPUT_PRICE, RESERVE)):
        raise ValueError("positive finite rates and reservation required")
    for key in ("max_billable_input_tokens", "max_billable_output_tokens"):
        if type(SETTINGS.get(key)) is not int or SETTINGS[key] < 2048:
            raise ValueError("documented billable token bounds are required")
    max_output_tokens()
    # Bytes conservatively cover accepted input and a possibly billable rejected
    # oversized prompt; do not assume rejection means zero input usage.
    ceiling = (max(160_000, SETTINGS["max_billable_input_tokens"]) * INPUT_PRICE +
               SETTINGS["max_billable_output_tokens"] * OUTPUT_PRICE)
    if ceiling > RESERVE or RESERVE > 1:
        raise ValueError("reservation must cover the documented bound and fit the smoke budget")
    if any("REPLACE_" in str(SETTINGS[k]) for k in ("model", "price_verified_at")) or base.hostname == "model_api_host":
        raise ValueError("fill the local configuration before enabling paid calls")
    if set(SETTINGS.get("request_options", {})) - {"chat_template_kwargs"}:
        raise ValueError("only chat_template_kwargs inference options are supported by this gate")
    return SETTINGS["base_url"].rstrip("/"), SETTINGS["model"]


def connect():
    RESULTS.mkdir(parents=True, exist_ok=True)
    db = sqlite3.connect(DB, timeout=30)
    db.row_factory = sqlite3.Row
    db.execute("PRAGMA journal_mode=WAL")
    db.execute("PRAGMA synchronous=FULL")
    db.executescript("""
      CREATE TABLE IF NOT EXISTS calls (
        id TEXT PRIMARY KEY, scenario TEXT, stage TEXT, variant TEXT,
        started REAL, ended REAL, reserved REAL, charged REAL, status INTEGER,
        usage TEXT, traceparent TEXT, request_file TEXT, response_file TEXT);
      CREATE TABLE IF NOT EXISTS lease (
        singleton INTEGER PRIMARY KEY CHECK(singleton=1), scenario TEXT,
        stage TEXT, variant TEXT, expires REAL, max_calls INTEGER);
    """)
    return db


def start(scenario, stage, variant, seconds=240, max_calls=14):
    if stage not in STAGES or not (1 <= seconds <= 600 and 1 <= max_calls <= 40):
        raise ValueError("invalid bounded lease")
    with connect() as db:
        ensure_budget(db, stage)
        db.execute("INSERT OR REPLACE INTO lease VALUES (1,?,?,?,?,?)",
                   (scenario, stage, variant, time.time() + seconds, max_calls))


def stop():
    with connect() as db:
        db.execute("DELETE FROM lease")


def ensure_budget(db, stage):
    total = db.execute("SELECT COALESCE(SUM(COALESCE(charged,reserved)),0) FROM calls").fetchone()[0]
    subtotal = db.execute("SELECT COALESCE(SUM(COALESCE(charged,reserved)),0) FROM calls WHERE stage=?", (stage,)).fetchone()[0]
    if total >= 18 or total + RESERVE > 20 or subtotal + RESERVE > STAGES[stage]:
        raise ValueError("budget exhausted; unresolved calls keep their reservation")


def reserve(traceparent=""):
    with connect() as db:
        db.execute("BEGIN IMMEDIATE")
        lease = db.execute("SELECT * FROM lease WHERE singleton=1").fetchone()
        if not lease or lease["expires"] < time.time():
            raise ValueError("no active scenario lease")
        ensure_budget(db, lease["stage"])
        count = db.execute("SELECT COUNT(*) FROM calls WHERE scenario=?", (lease["scenario"],)).fetchone()[0]
        if count >= lease["max_calls"]:
            raise ValueError("scenario call limit reached")
        call_id = str(uuid.uuid4())
        db.execute("INSERT INTO calls(id,scenario,stage,variant,started,reserved,traceparent) VALUES(?,?,?,?,?,?,?)",
                   (call_id, lease["scenario"], lease["stage"], lease["variant"], time.time(), RESERVE, traceparent))
    return call_id


def summary():
    with connect() as db:
        return [dict(row) for row in db.execute("""
          SELECT stage, variant, COUNT(*) AS attempts,
          SUM(COALESCE(charged,reserved)) AS committed_usd,
          SUM(COALESCE(charged,0)) AS usage_usd,
          SUM(CASE WHEN charged IS NULL THEN reserved ELSE 0 END) AS unresolved_usd
          FROM calls GROUP BY stage, variant""")]


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise ValueError("upstream redirect forbidden")


def invoke(payload, key_path, traceparent=""):
    base, model = validate_settings()
    if payload.get("model") != MODEL_ALIAS or payload.get("stream") or payload.get("n", 1) != 1:
        raise ValueError("only selected model, nonstreaming single completion allowed")
    output_limit = max_output_tokens()
    maximum = payload.get("max_tokens", payload.get("max_completion_tokens", 0))
    if not isinstance(maximum, int) or not 1 <= maximum <= output_limit:
        raise ValueError(f"output limit must be explicit and <= {output_limit}")
    if payload.get("service_tier", "default") not in ("default", "standard"):
        raise ValueError("only standard tier allowed")
    recorded_payload = dict(payload)
    payload = dict(payload, model=model, **SETTINGS.get("request_options", {}))
    raw = json.dumps(payload, ensure_ascii=False).encode()
    if len(raw) > 160_000:
        raise ValueError("request body exceeds experiment bound")
    key = Path(key_path).read_text().strip()
    if not key or "\n" in key:
        raise ValueError("secret file must contain one nonempty API key")
    # Extra inference options cannot override budget-relevant fields.
    if payload.get("model") != model or payload.get("max_tokens", payload.get("max_completion_tokens", 0)) != maximum:
        raise ValueError("request options cannot override model or token limits")
    if payload.get("stream") or payload.get("n", 1) != 1:
        raise ValueError("request options cannot enable streaming or multiple completions")
    call_id = reserve(traceparent)
    request_path = RESULTS / f"{call_id}.request.json"
    response_path = RESULTS / f"{call_id}.response.json"
    request_path.write_text(json.dumps(recorded_payload, ensure_ascii=False).replace(key, "[REDACTED]"))
    status, body = 599, b'{"error":"transport failure; reservation retained"}'
    try:
        req = urllib.request.Request(base + "/chat/completions", data=raw,
                                     headers={"Authorization": "Bearer " + key, "Content-Type": "application/json"})
        opener = urllib.request.build_opener(NoRedirect())
        with opener.open(req, timeout=50) as response:
            status, body = response.status, response.read(2_000_000)
    except urllib.error.HTTPError as error:
        status, body = error.code, error.read(2_000_000)
    except Exception:
        pass  # Never persist transport exceptions which may contain credentials.
    safe = body.decode(errors="replace").replace(key, "[REDACTED]").replace(base, "[REDACTED]")
    if CI_MODEL is None:
        safe = safe.replace(model, MODEL_ALIAS)
    response_path.write_text(safe)
    usage, charged = None, None
    try:
        usage = json.loads(safe).get("usage")
        if isinstance(usage, dict):
            inp, out = usage.get("prompt_tokens"), usage.get("completion_tokens")
            if type(inp) is int and type(out) is int and inp >= 0 and out >= 0 and inp + out > 0:
                charged = inp * INPUT_PRICE + out * OUTPUT_PRICE
    except (ValueError, AttributeError):
        pass
    with connect() as db:
        db.execute("UPDATE calls SET ended=?,charged=?,status=?,usage=?,request_file=?,response_file=? WHERE id=?",
                   (time.time(), charged, status, json.dumps(usage), request_path.name, response_path.name, call_id))
        if (CI_MODEL is not None and status != 200) or (charged is not None and charged > RESERVE):
            db.execute("DELETE FROM lease")
    return status, safe.encode(), call_id


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        try:
            if self.path != "/v1/chat/completions":
                raise ValueError("only chat completions enabled; embeddings and other paths blocked")
            size = int(self.headers.get("Content-Length", 0))
            if not 0 < size <= 160_000:
                raise ValueError("invalid request size")
            payload = json.loads(self.rfile.read(size))
            status, body, _ = invoke(payload, self.server.key_path,
                                     self.headers.get("traceparent", ""))
        except (ValueError, OSError):
            status, body = 400, b'{"error":{"message":"experiment gate rejected request","type":"invalid_request_error"}}'
        # SDK retries these status codes; report the original status in the ledger
        # but return non-retryable 400. Each upstream attempt is performed once.
        self.send_response(400 if status in (408, 409, 429) or status >= 500 else status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=["serve", "summary", "start", "stop"])
    parser.add_argument("--key-path")
    parser.add_argument("--bind", default="127.0.0.1")
    parser.add_argument("--scenario", default="smoke")
    parser.add_argument("--stage", choices=STAGES, default="smoke")
    parser.add_argument("--variant", default="smoke")
    args = parser.parse_args()
    if args.action == "serve":
        server = ThreadingHTTPServer((args.bind, 18090), Handler)
        validate_settings()
        server.key_path = args.key_path
        server.serve_forever()
    elif args.action == "start":
        start(args.scenario, args.stage, args.variant)
    elif args.action == "stop":
        stop()
    else:
        print(json.dumps(summary(), indent=2))
