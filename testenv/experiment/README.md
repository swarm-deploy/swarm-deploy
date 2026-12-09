# Tool loading experiment

This opt-in experiment compares A (the frozen router control), B (the frozen
initial loader), and C (the optimized loader in this branch). Ordinary builds
retain the router. C removes the separate routing completion; it does not add
another classifier. The same model and lexical retrieval settings must be used
for all variants.

## Isolated test environment

Requirements: Linux Docker with privileged DinD and Compose v2, Git, Python 3.12+,
Node/npm and the Go version in go.mod. Ports 12376, 18080, 18082, 17686 and 19090
must be available. The scripts use only their explicitly labelled disposable
Docker daemon, never the host Swarm. They do not prune host resources.

```bash
(cd ui && npm ci && npm test -- --run && npm run build)
python3 testenv/experiment/lab.py build A --ui
python3 testenv/experiment/lab.py build B --ui
python3 testenv/experiment/lab.py build C --ui
python3 testenv/experiment/lab.py up
python3 testenv/experiment/prepare.py
```

A is pinned to master commit `123ce7b7fbdb77f501c5fa7c9b9d4ee32831bb7c`.
B applies the included code-only `baseline-b.patch` to that same commit, so no
unpublished historical branch is needed. C builds committed HEAD with
`tool_load_experiment,tool_load_optimized,tool_load_recovery,tool_load_guidance`.
The publication branch additionally incorporates the later master package moves;
recorded run manifests identify the exact source used in each measurement.

The Compose overlay starts swarm-deploy, GitOps, Jaeger, node-journal 0.2.1 and
node-agent 0.2.2. The agent observes real Docker events and cgroup metrics on the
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
call. Limits: $20 total, no new calls after $18, stage caps 1/4/9/4/2 dollars,
24 calls and 300 seconds per scenario, at most 2048 output tokens (app: 1600),
160 KB request bound, no streaming, embeddings or multiple completions.
Documented billable token bounds must fit the reservation, including reasoning
if billed. The gateway makes one attempt, prevents redirects and maps retryable
upstream failures to non-retryable 400 while preserving original status in the
ledger. Never delete or replace `results/budget.sqlite` to reset the budget.

Before scenarios, check plain completion, tool call/result, the actual router
Structured Output schema and usage. This also consumes the same smoke budget:

```bash
python3 testenv/experiment/smoke.py /absolute/path/to/local-secret
python3 -m unittest discover -s testenv/experiment -p 'test_*.py'
```

## Reproducible scenarios

```bash
python3 testenv/experiment/compare_short.py --candidate C
python3 testenv/experiment/finish_short.py --variant C
python3 testenv/experiment/budget.py stop
python3 testenv/experiment/label_chats.py
python3 testenv/experiment/analyze.py
```

The main suite has 21 short-name dialogues. `finish_short.py` runs six frozen
held-out paraphrases and two additional repetitions of seven key cases. The comparison rotates A/B/C order,
uses separate chats and resets replicas before each dialogue. Git failure starts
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
`CONTINUATION_ASSESSMENTS.json` grades recorded runs only, not future repetitions.
`verify_recorded.py results/finish-short-C.json` checks before/after Specs, confirmed
replica changes, running tasks and persisted postmortem links without a model.
It does not score prose or replace manual factual review.
Do not overwrite failed runs with successful repeats or mix development/holdout
scores. Viewing saved UI chats needs no active model lease.

Published artifacts remove connection/model identifiers and secrets while retaining
usage, costs, failures, dialogue content and trace IDs. Raw originals and the active
SQLite ledger remain local. See `REPORT.md` for results and validation limitations.
Stop the gateway when finished; the labelled lab and its persistent volumes may
remain available for inspection.

## Validation scope

Run `make check` for the ordinary router build and the focused loader tests with
all four experiment tags. The legacy assistant chat mocks assume router-first
completion sequences; the full tagged suite still has failures recorded in the
report. Do not treat this opt-in experiment as a default-rollout change or claim
that the full tagged suite passes. No UI source code is changed; a local bundle
is built for browsing chats and is intentionally not committed.

Inspect the published recordings in a separate directory so they cannot overwrite
an active experiment's results or accounting:

```bash
mkdir -p /tmp/tool-load-recorded
tar -xzf testenv/experiment/artifacts/raw-results.tar.gz -C /tmp/tool-load-recorded
python3 testenv/experiment/verify_recorded.py /tmp/tool-load-recorded/results/c51-full.json
```
