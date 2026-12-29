# Tool loading experiment

The current build uses the tool-native Core + Extended `tool_load` architecture by default. This lab provides reusable assistant regression scenarios with a bounded model budget.

## Manual live E2E

Set two GitHub Actions secrets in the repository.

- `LLM_API_KEY` is the provider's API key.
- `LLM_API_ENDPOINT` is its OpenAI-compatible HTTPS base URL, such as
  `https://openrouter.ai/api/v1`. The gateway appends `/chat/completions`.

In **Actions → Assistant E2E → Run workflow**, select a trusted branch and
enter the provider's model ID. The default is `z-ai/glm-5.3:free` for OpenRouter.
Choose a model supporting tools and structured outputs. Provider charges may
apply. CI limits each scenario to 24 calls in five minutes and does not check prices.

The job compares the branch with its merge base with the default branch. On the
default branch it checks the last commit against its first parent. Without a
change under `internal/modules/assistant/`, the live job is skipped.

The [full suite](scenarios-short.json) runs in order on one isolated Swarm.
Each scenario starts a new chat. The first failure stops the job. See the job
summary for dialog excerpts, upstream HTTP statuses and runtime checks.

## Isolated test environment

Requirements: Linux Docker with privileged DinD and Compose v2, Git, Python 3.12+,
Node/npm and the Go version in go.mod. Ports 12376, 18080, 18082, 17686 and 19090
must be available. The scripts use only their explicitly labelled disposable
Docker daemon, never the host Swarm. They do not prune host resources.

```bash
(cd ui && npm ci && npm test -- --run && npm run build)
python3 testenv/experiment/lab.py build C --ui
python3 testenv/experiment/lab.py up
python3 testenv/experiment/prepare.py
```

C builds committed HEAD without experimental build tags.

The Compose overlay starts swarm-deploy, GitOps, Jaeger, node-journal 0.2.2,
node-agent 0.2.2, and cron-controller 0.1.1. The agent observes real Docker events and cgroup metrics on the
single inner Swarm node and persists its delivery spool. swarm-deploy connects
through `cluster.journal.endpoint`. Multi-node experiments need an agent on each
node. `prepare.py` creates real Git revisions/deployments and waits for delivered
container events and nonzero memory observations through the public API.

Fixtures include duplicate `whoami` names, a missing image, an init job exiting
42 with retained logs, and an injected instruction in application logs. Delivery
is asynchronous. Service events can lack a stack name while container events have
one; exact timeline correlation can therefore omit some raw service events.

UI/chats: http://127.0.0.1:18080/overview?assistant=chats

Jaeger: http://127.0.0.1:17686 (search operation `assistant.Run`).

## Model access and cumulative budget

Copy `model.example.json` to ignored `.model.local.json`, or set
`EXPERIMENT_MODEL_CONFIG` to a local JSON file outside the repository. Fill the
exact compatible endpoint/model, verified regional rates/date, documented maximum
billable token bounds and supported inference options. Example rates describe
this recorded experiment; verify them before a new experiment. Only
`chat_template_kwargs` is accepted in `request_options`; configure it consistently
across every variant. Accepted thinking controls alone do not prove that hidden
reasoning is disabled.

Keep the API key in a separate secret file. It is read only by the host gateway,
never copied into Docker, Git, traces or request artifacts. The app receives the
alias `experiment-model` and a dummy credential. The default local bridge address
is 172.17.0.1; verify your Docker bridge and adjust the local gateway bind and
`swarm-deploy.yaml` together if needed.

```bash
python3 testenv/experiment/budget.py serve --bind 172.17.0.1 \
  --key-path /absolute/path/to/local-secret
```

The durable SQLite ledger reserves a conservative amount before every attempt,
including failures. Missing usage keeps that reservation. No lease means no paid
call. Limits: $20 total, no new calls after $18, stage caps 1/3/8/6/2 dollars,
24 calls and 300 seconds per scenario, up to 4096 output tokens when covered by `max_billable_output_tokens` and reservation (chat app default: 1600; reasoning postmortem minimum: 4096),
160 KB request bound, no streaming, embeddings or multiple completions.
Documented billable token bounds must fit the reservation, including reasoning
if billed. The gateway makes one attempt, prevents redirects and maps retryable
upstream failures to non-retryable 400 while preserving original status in the
ledger. Never delete or replace `results/budget.sqlite` to reset the budget.

For a new campaign, set `EXPERIMENT_RESULTS` to a separate local results directory
for both the gateway and every runner process. Keep that path fixed across all
restarts and scenarios in the campaign; retain previous campaign ledgers.

Before scenarios, check plain completion, tool call/result, and usage. This also consumes the same smoke budget:

```bash
python3 testenv/experiment/smoke.py /absolute/path/to/local-secret
python3 -m unittest discover -s testenv/experiment -p 'test_*.py'
```

## Optional trace scenario

Use [scenarios-traces.json](scenarios-traces.json) only on a prepared lab
with an approved model budget. Enable [Trace Explorer](../../docs/assistant/configuration.md#trace-explorer)
in the lab configuration before uploading it. Point the endpoint at an
isolated reader reachable from the inner network and seed the
[checkout fixture](../README.md#check-trace-explorer-without-an-llm) on that reader.
With variant C active and the budget gateway running, use the existing runner.

```sh
python3 testenv/experiment/run.py --variant C --suite testenv/experiment/scenarios-traces.json --ids trace-checkout
```

Compare the recorded diagnosis and tool calls with the scenario's expected evidence.

## Diagnostics without tool hints

Run [five diagnostic questions and one inventory control](scenarios-diagnostics.json)
in separate read-only chats on a prepared lab with a model budget. For trace
investigations, connect Trace Explorer to the lab's own Jaeger instance. Repeat
with the integration disabled to check how the assistant reports missing evidence.
The checkout fixture above is optional for this suite.

```sh
python3 testenv/experiment/run.py --variant C --suite testenv/experiment/scenarios-diagnostics.json --ids all
```

The runner makes a fresh `GET /api/v1/stacks` for the individual request and
the inventory control. Only the request time in Moscow enters the first of
these questions. Compare `turns[].input` with `stack_request.started` (Unix
seconds) and the server spans in Jaeger. `client_ms` includes the client wait.
The inventory counts stay in the local result for review.

The outage question uses 17:03 Moscow time today. Run it after that time or
adjust the time in a local suite copy to match a known controller update.
The suite creates no outage or HTTP 500. Check the first source, actual UTC
interval, evidence and final answer separately against each `expected` field.
Use local gateway records to inspect search arguments omitted from telemetry.
Record missing data separately from a wrong source or time range.

## Reproducible scenarios

```bash
python3 testenv/experiment/compare_short.py --candidate C
python3 testenv/experiment/finish_short.py --variant C
python3 testenv/experiment/budget.py stop
python3 testenv/experiment/label_chats.py
python3 testenv/experiment/analyze.py
```

To run only the Telegram alert regression on a prepared lab with the budget gateway running, use

```bash
python3 testenv/experiment/compare_short.py --candidate C --ids S25-messenger-origin
python3 testenv/experiment/verify_recorded.py "${EXPERIMENT_RESULTS:-testenv/experiment/results}/short-comparison-C.json"
```

`S25-messenger-origin` starts a disposable Swarm service named `testenv-infra_assistant-telegram-bot`
that exits with code 1. Once Node Journal records two distinct failed containers, the fixture
seeds a one-second resolved `messenger_unavailable` alert at the first exit. No Telegram credentials
or calls to Telegram are needed. The first message attaches the alert by ID. The second asks for
Docker evidence and a postmortem. Cleanup removes the service and seeded alert.
The verifier checks that the model saw bot exits, that only the alert is linked and that the
root cause remains empty. Review the first answer and postmortem text for correct attribution
to the built-in notification client and for unsupported claims about delivery or causation.

The main suite has 25 short-name dialogues (including `S22-node-postmortem`, which seeds three historical 48h-old resolved `node_disconnected` alerts plus node/container journal events via the `node-disconnect-history` fixture and cleans up the seeded alerts afterwards, as well as `S23-cron-list` and `S24-cron-start` against `cron-controller`). `finish_short.py` runs six frozen
held-out paraphrases and two additional repetitions of seven key cases. The suite uses separate chats and resets replicas before each dialogue. Git failure starts
only after a real error alert is visible; a fixture timeout is recorded separately
without a model call. Faults are restored in `finally`. Journal history is real
and append-only, so counts grow between runs; before/after specs are retained.
Never send manual chats during an automated lease. To chat manually, open a
separate bounded lease with `budget.py start --scenario manual-UNIQUE --stage
reserve --variant C`, then stop it. All calls still count toward the same cap.

`results/` stores raw dialogues, tool requests/results, before/after specs, tasks,
postmortems, traces and all model attempts. `analyze.py` uses API usage for tokens;
prompt component diagnostics are explicitly character counts. Do not equate
characters with tokens. Outcomes require factual review; no model judge is used.
`verify_recorded.py results/finish-short-C.json` checks before/after Specs, confirmed
replica changes, running tasks and persisted postmortem links without a model.
It does not score prose or replace manual factual review.
Do not overwrite failed runs with successful repeats or mix development/holdout
scores. Viewing saved UI chats needs no active model lease.

Keep raw results local; do not commit traces, requests, responses or model credentials. Stop the gateway after testing.
