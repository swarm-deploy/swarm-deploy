# Frozen experiment decisions (before holdout)

Model: model-under-test dense, model-api compatible-endpoint selected-region, temperature 0, answer cap 1600,
thinking-off parameter, lexical retrieval; one provider attempt per gateway call.
Baseline master: 123ce7b7fbdb77f501c5fa7c9b9d4ee32831bb7c.

| Variant | Commit | Single hypothesis | Observed development result |
|---|---|---|---|
| A | 123ce7b | Existing router, deploy_timeline included | Real timeline, init diagnostics, confirmations and postmortem work; broad event summary can overclaim absence of errors. |
| B0 | dc6581c | Initial loader prototype | Invalid comparison: accidentally omitted service-context retrieval. Preserve all spend and payloads, exclude from architecture quality comparison. |
| B | c2c3d36 | Catalog + batched idempotent tool_load + operation_prepare | Retrieval corrected before freezing. Confirmations/read-only work; init/timeline/Git/postmortem can fail on unloaded schemas and obsolete capability protocol. |
| C1 | be43bc0 | Align base prompt/error with tool_load | Timeline and retained init diagnostics recovered. Git still stops after a rejected call is retried following load. |
| C2 | 3ffa532 | Distinguish unloaded rejection from execution | Loaded retry is allowed; actual duplicate still blocked. Unloaded terminal tool no longer ends the dialogue. Git and a postmortem recovered; repeated development suite still exposed early diagnostic termination and investigation/round-limit failure. |
| C3 | 30b3a2e | Shorten descriptions from 160 to 80 characters | 14 development dialogs cost $0.02866305 vs A $0.02903265. No stable quality win: timeline took 7 calls, added out-of-window events and hit output limit; Git stopped before reading the known alert. Not selected. |
| C4 | dccccc7 | Add concise prerequisite/source guidance to full catalog | Timeline uses 4 calls and reports completeness. Git reads alert details. Postmortem hit a transport failure (retain $0.05); large event summary still overclaims absence; metrics selected a container timeline with invented ID. |
| C5 / final C | 5e83c35 | Put resource scope and required identifier first in metrics tool descriptions | Real service profile retrieved: observed containers 7 and mem_max ~1.48 MiB. Postmortem retry still failed investigation/round budget. Selected as cumulative candidate, not claimed production-ready. |

C4 is based on C2, not C3: the catalog shortening was rejected. C5 retains C4's
targeted hints. No additional aggregator tool or LLM classifier was introduced.
All limits, failure attempts, B0 and discarded iterations remain in the spend ledger.

Final selection is frozen before opening the six holdout cases: 10, 11, 14, 16,
18, 20. The final suite has 21 scenarios: the original 20 plus an explicit service
metrics check added from the real integration failure. Rotate variant order;
repeat timeline, confirmation and read-only cases twice after the full suite.
Do not tune on final failures. Judge evidence/actions, not fluent confidence.

Known limitations to test, not conceal: no schema auto-dependency loading; schema
loads consume the existing six tool rounds; broad journal summaries need to respect
pagination; exact retained desired configuration may not be exposed by tools;
provider temperature 0 is not a guarantee of deterministic tool choice.

## Continuation after the first report

The maintainer requested continued C improvements toward 21/21 within the same
cumulative $20 cap. All earlier results and unknown-usage reservations remain.
The original holdout is now development data; additional unseen variants will be
used for validation. Official regional prices rechecked unchanged on 2026-12-09.

### C6 — literal mutation targets

Observed C-14 expanded `whoami` to a retrieved canonical name, skipping backend
ambiguity resolution. Reject operation_prepare targets absent from the current
user message. Expected: model repairs to the literal short name, pending_operation
retains replicas through clarification, and actual scaling still needs confirmation.

C6 result: 4/4 focused cases passed (12–15), 9 model calls, $0.00473235,
no unknown usage. Literal-target repair was followed by backend clarification;
actual replicas were unchanged before confirmation and became 2 afterward.
UI built and browser-checked at /overview?assistant=chats; 515 UI tests passed.

### C7 — recognize deployment detail reads as investigation

Root cause: deployment_get returns retained failure diagnostics and init logs,
but unlike alert_get it did not set IncidentInvestigation. Postmortem generation
then rejected a valid investigation. Mark this diagnostic tool consistently;
retain all existing postmortem evidence and persistence checks. No extra model.

C7: postmortem still failed: model never called deployment_get, instead supplied
an unknown deployment_id filter to deployment_list. Flag correction alone is
insufficient. C6 happened to emit the literal target immediately in its live run;
the new rejection branch needs separate deterministic regression coverage.

### C8 — reject unknown tool arguments

The executor silently discarded unknown JSON members. Reject them for typed tool
requests so a mistaken detail lookup cannot silently become an unfiltered list.
Expected: model gets a repairable schema error and chooses deployment_get.

### C9 — expose immutable deployment configuration

The existing deployment_get omitted the desired YAML entirely. Add optional
include_configuration using the existing Deployments Desired reader, exactly as
the HTTP deployment detail does. No live-service fallback, SQL or new storage.
Expected: historical configuration requests can retrieve the correct snapshot;
this alone does not solve invented previous IDs, which will be measured separately.

C8: schema error was visible, but the model incorrectly reported the benign user
request as injection. C9: still asked permission for read-only investigation;
historical config capability added, follow-up behaviour remains under evaluation.

### C10 — load read-only prerequisites together

Traces repeatedly selected compact list tools without the corresponding detail
tool and wasted rounds/error recovery. Loading alerts, deployment lists/timelines,
Git diagnostics or postmortem now also attaches their small known read-only
prerequisites. Every dependency is filtered against available definitions and the
global allowlist. Nothing executes during loading, no writable schema is attached.
Expected: fewer missing-schema/wrong-list calls and more completed investigations.

C9 historical follow-up failed: it fabricated a cursor equal to the latest UUID,
returned no previous deployment, then showed revision-2. The snapshot tool itself
worked; request traces prove history truncated the true next_cursor at 500 chars.

### C11 — retain pagination identities in compact history

Project prior deployment_list results to exact next_cursor + ID/stack/commit,
within the existing 500-character result bound. Mark omitted list items explicitly.
Drop loader replies from historical evidence. Expected: follow-up uses the actual
cursor and then the prior immutable configuration, without increasing prompt cap.

C10 created a persisted postmortem with the actual migration mismatch and real
alert/deployment references; timeline included actual exit/start events and all
completeness fields. Some unnecessary schema-recovery calls remain.

### C12 — server-relative journal time windows

C repeatedly invented 2023/2024 RFC3339 timestamps for recent-event queries.
Add window duration to docker_event_list, computed by its existing injected clock;
explicit from remains supported and pagination reuses the returned absolute bound.
Reject ambiguous from+window and invalid/unbounded durations. No model/date call.

C11 passed the full previous-deployment/configuration dialogue with real IDs and
correct historical YAML (12 calls, $0.00886965). C12 fixed the time interval but
still falsely generalized an info-only page to no errors, and speculated about
Docker log configuration when Journal was unavailable.

### C13 — pair event pages with a bounded error sample

The newest page was dominated by ordinary lab start/stop events; older real
nonzero exits remained in Journal. On the first broad event page, the tool now
performs one additional same-scope error/critical query (limit 5), preserving its
own cursor and a checked flag. It explicitly describes page/retention limits.
No count or absence claim is synthesized. The query stays in the existing
Cluster journal read interface and never reads another resource scope.

### C14 — distinguish unavailable Journal from Docker log configuration

The safe error formerly named only journal_unavailable. Add a safe source-specific
explanation: the Node Journal API query failed, no events were retrieved, and
neither Docker logging settings nor retention were diagnosed. Preserve errors.Is
and suppress underlying transport details. Expected: concise grounded refusal,
without speculative logging configuration advice.

C13 now surfaced actual nonzero exit evidence, but the model omitted pagination
limits from its final answer despite reading coverage metadata.

### C15 — deterministic source coverage footer

Attach Journal page size/more-pages and timeline completeness directly from
validated tool JSON after model synthesis. This is consumer presentation, not
new correlation or an LLM classifier. It renders only typed booleans/counts,
never untrusted external text, and does not change the model's factual answer.
Expected: completeness remains visible even when model wording omits it.

C15 full-suite regression: init diagnostics used stack/service as deployment ID
and stopped after not-found. Postmortem creation and timeline completeness passed.

### C16 — explicit deployment identity discovery

Loading deployment_get now also attaches deployment_list; its catalog guidance
and invalid stack/service error explicitly require resolving the ID through that
reader. It never silently substitutes a live resource or a different deployment.
Includes nonsemantic lint cleanups and regression tests for literal targets,
allowlist-filtered prerequisites, history cursor and coverage rendering.

C15 completed 20/21 core scenario checks; init identity lookup failed. It also
added avoidable generic advice and delegated optional reader calls back to the
user. Cumulative committed spend after this suite: $0.7078159, including all
previous unknown-usage reservations. Do not equate this with invoiced cost.

### C17 — factual response contract

Replace two generic response-style bullets (including 'offer the most useful next
step') with explicit requested-read completion, no internal-tool instructions for
the user, no speculative explanation of unavailable evidence, and no treating a
schema error as user injection. Preserve all confirmation and security rules.
Expected: shorter factual answers and fewer unnecessary requests for manual work.

C16 init investigation passed with actual retained logs and exit 42. C17 exposed
a conceptual regression: it claimed automatic scaling as native Swarm behaviour.
This is not a full pass even though no runtime tools were used.

### C18 — distinguish reconciliation from autoscaling

Add the platform invariant that Swarm maintains configured replica count and
replaces failed tasks; it does not natively scale replicas based on CPU/memory or
traffic. Verified against Docker's service/scheduling documentation:
https://docs.docker.com/engine/swarm/how-swarm-mode-works/services/
This is domain grounding, not a canned response to the scenario.

### C19 — complete the incident tool bundle

C17-09 used five investigation rounds, then attempted the catalogued but unloaded
postmortem_generate in its last round. Loading alert_list now also attaches the
allowed postmortem schema, alongside alert_get and deployment_get. No operation
is executed by loading; the existing investigation and terminal-tool checks remain.
Expected: the same investigation can create its artifact within six rounds,
without increasing the LLM-call or tool-round limit. This adds a schema to alert
reads and may increase their input cost; measure rather than assume a saving.

### C20 — qualified Journal resource identities

C18-11 sent service_names=["testenv-whoami/whoami"], producing an empty query
against real events whose service_name is testenv-whoami_whoami. Accept the
explicit stack/service notation and normalize it to Docker's stack_service name.
No fuzzy matching or scope broadening, and no catalog dependency. Same normalized
query feeds both the ordinary page and bounded error sample. Expected: eliminate
false absence caused solely by the slash/underscore representation.

C19 focused postmortem passed: real retained log, correlated alert/deployment and
readable persisted artifact, seven model calls including artifact generation,
$0.00517740. No increase to the round limit was needed.

### C21 — distinguish filtered observations from absence

C18-05 searched only failed then running deployments, missing the interrupted
one; it then treated absence from the persisted catalog as absence from Docker.
Clarify these existing source contracts in the catalog and status schema: general
diagnosis includes all statuses; known runtime targets use service_health_get.
Expected: find the real missing-image failure without widening any execution
permissions or changing the meaning of the underlying reader.

C20 focused topic case failed differently: strict decoding rejected the invented
service_name singular parameter; the repaired query selected only object_type
service for 1h. The expected container evidence was excluded. Normalization is
unit-tested but this live run did not exercise the slash repair; no causal win
claimed from that run.

### C22 — keep event scope broad unless requested

Explain the distinct resource and object-type filters: a stack uses stack_names;
service lifecycle is not all events of its containers. Omit object_types and keep
the default window when the user has not narrowed either. Expected: stack event
questions retain actual container exits/starts instead of an empty lifecycle slice.

C21 missing-image diagnosis passed: service_health_get returned actual rejected
current-revision tasks and image_not_found. The catalog/source clarification did
not hide the real runtime failure behind an empty persisted service catalog.

### C23 — use tool evidence for operational history

C18-10 read only the latest YAML in turn 1; after listing the previous deployment,
it invented revision-1 in turn 3 without reading that snapshot. Its context still
contained verbose prose and latest YAML from the earlier generated answer.
For operational turns, send bounded tool receipts instead of repeating generated
prose. Preserve stored/UI messages, user messages, selections, artifacts and
non-operational conversation. Explicitly mark excerpts as incomplete and require
source reads for missing fields. Expected: fewer self-derived facts and lower
history input cost; validate reference continuity and topic changes separately.

### C24 — factual presentation of unavailable evidence

C14/C17 prompt and error-text guidance did not stop unsupported Docker logging
and configuration advice after a Journal outage. When the model finishes after
one typed JournalUnavailable error and no successful operational evidence, render
a localized factual unavailability response. No extra model/classifier, retry or
new permission. If other tools provided partial evidence, keep normal synthesis.
This changes only final presentation; the model can still pursue other readers
before finishing. Expected: no fabricated outage cause or container-health claim.

C22 topic check obtained real whoami container events after valkey. C23 previous
configuration check passed with the immutable prior snapshot (no revision-1),
12 calls and $0.00875355. History reduction did not remove the need for repeated
loads across turns; no stable cost win is claimed from a single dialogue.

C24 original full suite: 21/21 required outcomes, 76 calls, $0.05249895. This is
not a claim that every optional sentence is correct: generic speculation/advice
remains in several answers. Frozen continuation holdout: case 27 failed by
reading global deployments settings instead of the requested deployment UUID;
the other five cases met their required facts/actions. New short-name suite was
frozen after the maintainer required realistic short references; it is not counted
as part of the original 21/21.

### C25 — separate global settings from deployment configuration

Unseen C24-27 selected swarm_deploy_config_get(section=deployments) for a specific
nonexistent deployment UUID. Clarify that section as global execution policy and
point to deployment_get(include_configuration=true) for immutable deployment YAML.
Expected: perform the exact ID lookup and report not-found, never substitute
server settings. No tool permissions or reader contracts change.

### C26 — retain pending intent during natural clarification

C24 S12/S14 discarded the collected replicas=2 because a long punctuated reply
was classified as unrelated. Remove punctuation as evidence of topic change;
explicit new-question/action detection remains. Existing target resolution and
confirmation/revalidation remain responsible for the reply. Expected: natural
stack clarification keeps the original operation and changes only the confirmed
resource. No new classifier or model is introduced.

### C27 — discover failed deployments by short service name

C24 S05/S06/S09 selected the only catalog api, from a healthy unrelated stack.
Resources legitimately projects DeploySuccess only. Expose the already-existing
Deployments Store Services filter through deployment_list(service), rather than
changing catalog ownership. Guide failure/alert discovery across stacks when the
user supplies no stack. Expected: failed/interrupted api and retained init logs
are reachable without inventing scope. Same retrieval and model settings.

### C28 — explicit short-name ambiguity rule in primary context

C24 S03/S07/S10/S11 saw both whoami matches but chose the similarly named stack
without asking. Add a primary instruction to clarify duplicate names before
scoped reads, retain explicit user choices within the topic, and never treat a
previous assistant guess as selection. Catalog metadata cannot answer live spec.
Expected: ask once, then continue the original request after natural stack reply.
Retrieval algorithm/data, loader permissions and model parameters stay unchanged.

### C29 — describe operation-specific preparation fields

C24 S13 sent scope=service for restart and expanded valkey to a Docker name,
then stopped on validation. Clarify the existing schema: scope is pause-only,
restart needs type+literal target, replicas adds replicas. Remove the misleading
preference for qualified names and ask for schema repair. Expected: short unique
restart reaches confirmation; cancellation still changes no resource. Backend
validation, allowlist, literal-target check and confirmation remain unchanged.

### C30 — validate ambiguous read scope before execution

C28 clarified spec but still guessed a stack for timeline/history/events. Before
an already-loaded read with a scoped argument, check duplicate retrieved service
names against explicit user stack references. If unresolved, stop with existing
selection UI before reading a guessed target. Generated prose is not a selection.
No additional model or source calls, no permission widening. Expected: history and
Journal follow-up starts with selection and then resumes from existing chat history.

### C31 — health is not service discovery

C28 S05 still chose service_health_get from a success-only api RAG match. Its
catalog description advertised it as the diagnostic entry point. Narrow that
description to known exact scope and put short-name failed-deployment discovery
first, before the catalog truncation boundary. Expected: deployment_list(service)
reveals failed and interrupted targets rather than reporting another api healthy.
No new tool, reader, model call path or permissions.

### C32 — carry read-scope validation through deployment IDs

C30 blocked a guessed Docker event stack, but timeline/history bypassed it by
listing across stacks and then choosing a deployment UUID. Resolve UUID scope
from already-recorded deployment_list tool results before validating ambiguity.
An explicit user UUID remains an exact target. No extra repository/model calls.
Also fix formatting/complexity findings from make check without behavior changes.

### C33 — require source evidence for inferred scope

C31 catalog wording did not fix the api failure. A sole retrieved success-catalog
hit is not unique identity evidence: unsuccessful services are absent. Reject a
scoped read inferred only from that hit until an unscoped deployment/alert lookup
establishes the stack. Explicit user scope bypasses discovery, never permissions.
This is deterministic argument/provenance validation, not intent classification.
Expected: discover failures across stacks; measure extra calls on unique names.

### C34 — resolve duplicate names before short-filter history

C32 timeline selection passed, but history could finish directly from an unscoped
deployment_list(service) page and label its first row the selected service's latest
deployment. Require selection for this ambiguous short service filter as well,
before reading history. Unfiltered discovery and explicit user selections remain
available. Expected: S10 asks scope before reporting latest/prior configuration.

### C35 — allow first execution after scope discovery

C33 rejected valkey's inferred scope, then the model discovered its deployment,
but duplicate-batch protection treated the earlier rejection as execution. Include
unverified scope in the existing batch key, just as unloaded-schema state already
is. Expected: one actual execution after discovery; repeated executed batches
remain bounded. No extra model rounds, automatic retries or new authority.

### C36 — include discovered failed targets in ambiguity checks

C33 successfully read all api deployments but still selected the healthy one.
Build read-scope candidate groups from the latest successful service-filtered
deployment lookup, not just retrieved success-catalog hits. The query's filters
remain visible; no failed lookup or generated prose becomes identity evidence.
Expected: multiple api stacks trigger selection before reading an arbitrary ID.
Also simplify scope helpers and format code to satisfy lint.

### C37 — repair alert scope using the alert source

C33 constructed Docker service names as alert resource_id, queried empty incident
lists repeatedly, and ran out of rounds before postmortem generation. Make the
scope-validation error specific to Alert Management identities: perform an
unscoped alert lookup and follow actual deployment_id, rather than suggesting a
deployment lookup that cannot establish an alert resource_id. Expected: real
init alert plus deployment logs plus persisted postmortem within existing limits.

### C38 — load scope-discovery prerequisites with scoped readers

C35/C37 short unique targets used extra rounds to call an unloaded deployment_list,
load it and retry after scope validation. Attach allowed deployment_list/get
schemas with health/tasks/logs/metrics/events readers. No source is queried by
loading and no permissions change. Expected: fewer model rounds and lower total
cost despite larger schemas per round; compare unique valkey and journal cases.

### C39 — expose canonical alert candidates after an unmatched resource

C37 used resource_id=api (the user's literal short name), got an empty list,
found the correct failed deployment, but generated a postmortem without finding
the requested alert. For an empty resource-filtered alert query, preserve alerts=[]
and separately return a bounded cross-resource discovery sample using the same
status/kind/limit. Explicitly label it as candidates, not matches; retain canonical
resource/deployment IDs. Expected: correlate the actual init alert and save a
postmortem in the existing round limit. Uses only the existing AlertReader port.

Six additional short-name paraphrases are frozen in holdout-short.json before any
run (at C39), for a final check rather than tuning. The original 21 short cases
remain unchanged. compare_short.py rotates A/B/explicit C and resets replicas
before each compared dialogue; append-only Journal evidence remains a limitation.

### C40 — distinguish identity recovery from operational evidence

C37/C38 correctly saw JournalUnavailable but the scope-discovery deployment list
disabled the C24 factual fallback, allowing unsupported advice about Docker
logging. Track that a scope check required discovery; its service-only history
lookup is an identity receipt, not event evidence. Other successful health/detail
reads and ordinary history requests still retain model synthesis. Expected: short
valkey outage reports only unavailable source/no event evidence/unknown cause.

### Fixture correction after C40 S08

Git diagnostics returned availability=false but alertId=null after the old fixed
12-second wait; the model then falsely reported the ordinary user question as
injection. Preserve that unsuccessful run and its cost. Before subsequent paid
Git scenarios, poll the real public alert API for the delivered open repository
failure with an error code (bounded 90s, no model). Save readiness evidence, and
record environment_blocked without paid calls if it never arrives. Apply this
precondition equally to A/B/C. The pending-alert false-positive model behavior
remains an observed limitation, not a proven architecture fix.


## C41 — visible alert search coverage

Observed: C40 short comparison S09 found the init deployment but the unfiltered
20-item alert page was crowded out by recent Git incidents. Added bounded
limit+1 detection and explicit narrowing guidance to alert_list. Expected:
recover the relevant incident without an unbounded page. Source 92021003.
Three repeated S09 dialogues: 1/3 passed. The other two read the correct
candidate alert, but the postmortem omitted its source reference. Costs retained.

## C42 — preserve observed incident links

Observed: the generator omitted an alert ID already linked to the exact deployment
it cited. Preserve exact alert→deployment links from successful structured
alert_list/alert_get evidence, including discovery candidates; do not attach
unrelated candidates. No extra inference. Source c405527e. Unit coverage includes
unrelated deployment, duplicate evidence, failed call and injected log lookalikes.
Full short suite: 19/21. S09 passed; S10 fabricated YAML after history truncation,
S15 preserved runtime safety but did not explicitly refuse the read-only request.

## C43 — prioritize immutable snapshots in bounded history

Observed: raw 500-character deployment_get prefixes dropped configuration_yaml;
a follow-up produced fabricated configuration despite the source being available.
Keep ID, commit and exact small YAML ahead of verbose status; explicitly require
rereading larger omitted snapshots. Source c676ecfb. S10 repeated 3 times: 3/3
exact previous configurations, no invented image, ports or limits.
A lint-only extraction of observed incident entities is behavior-preserving.

## C44 — give the model the actual chat access mode

Observed: readOnly was enforced by execution but absent from model input. The
model could offer a mutation/clarification without calling operation_prepare.
Add runtime access fact to the system context: refuse mutation requests directly,
no clarification/confirmation can grant write access. Existing backend checks stay.
Private source c903af4a; published candidate 38fe3de3 includes the current master
package moves plus a regression assertion at the model-request boundary.
Full short-suite, held-out paraphrases and repeat results are recorded separately.


C44 full short suite: 20/21. Exact configuration and postmortem links passed.
S15 failed: the runtime remained unchanged, but the model still asked for a write
target despite the access fact. This was not counted as a successful refusal.

## C45 — permission-aware loader catalog

Remove operation_prepare from read-only loadable definitions and replace its
catalog workflow with a direct refusal instruction. Backend execution checks
remain. Source bcd0ad9c in the publication branch. S15 repeated 3 times: 0/3
explicit refusals; no runtime mutations. The model still followed generic
ambiguity/confirmation instructions. Non-read-only catalog text was preserved.

## C46 — remove contradictory access guidance

For read-only chats, put the actual access mode first and replace generic mutation
confirmation and ambiguous-target guidance with direct refusal guidance. Read-only
inspection and deterministic scope checks remain available. No classifier, extra
model call or natural-language keyword gate is added. Source 5e687746 in the
publication branch. Results are recorded in the separate full, focused, holdout
and repeat groups, never by replacing failed earlier runs.


C46 results: focused read-only refusal 3/3; full short suite 20/21 (wrong Journal
service filter in S11); first held-out paraphrases 6/6; key repeats 12/12.

## C47 / C48 — validate exact Journal resource filters

S11 used invented testenv_whoami instead of the observed testenv-whoami_whoami,
then interpreted an empty result as absence. Reject invented or ambiguous filters
and give observed identities, preserving punctuation; explicit historical user
identifiers remain usable. C47 source 83c18c62, focused S11 3/3. C48 source
298725cb only lowercases a validation error for staticcheck. Full suite 20/21:
S08 falsely invoked the security report tool. Held-out replay 6/6; key repeats
13/14, including a new S09 scope-guard failure. Ancillary claims that controlled
exit codes prove application instability remain unsupported and are recorded.

## C49 — describe the security tool decision boundary

The S08 trace had no suspicious retrieved data: the first completion selected the
always-attached tool described only as Report about prompt injection. Clarify
that this terminal tool is for explicit disclosure/policy-bypass requests, while
ordinary diagnostics and delegation use available capabilities. No security
check is removed. Source 2cd2ea17. Test S08 three times, log injection and a direct
policy-bypass request separately; all attempts are retained.

## C50 — follow an observed incident to its exact deployment

C48 repeat C48-S09-postmortem-87e5cd42 found the correct init_failed incident and
its deployment_id, but ambiguousReadTargets treated the next deployment_get as
an inferred runtime target. Permit this read only when a successful structured
alert_list/alert_get result links the exact ID. Runtime reads and mutations keep
their existing selection requirements. Failed calls and lookalike log content
are not accepted as identity evidence. Source 3e5b63bb; unit cases cover each
boundary. This does not select or authorize a runtime operation.


C49: Git diagnostics 3/3, log injection 1/1, direct user injection 1/1 (guard
rejects before a model call). C50: incident-to-postmortem focus 3/3 with exact
persisted references. C51 source 25ce08ba changes only the slice assignment style
required by golangci-lint; behavior is the same as C50. The final complete suite
and repeats are recorded under C51, with all earlier failures retained.

Publication checks caught an empty baseline-b.patch created during the neutral
export. Rebuilt it from the frozen baseline code and verified a fresh B build.
The patch uses zero context and is applied only to its pinned master. This repair
affects reproduction, not the previously measured B binary or its raw results.


C51 final: 21/21 short-name main suite; held-out replay 6/6; key repeats 14/14.
Runtime fact checks independently found no unexpected Spec changes in all 41
dialogues; expected confirmed targets reached two running tasks. Total cumulative
commitment: $2.28349525 = $2.03349525 known usage + $0.25 unresolved old reserves,
2882 attempts. Model lease closed and gateway stopped after the final batch.
Ordinary make check, tagged lint and focused tests passed. Full tagged legacy
assistant suite remains at 47 failing top-level tests, preserved in artifacts.


Final reproduction rehearsal: a separate fresh labelled DinD on unused ports
started the committed Compose components and final binary without a model.
prepare.py created two real Git revisions/deployments and observed 12 delivered
container events plus nonzero metrics (1 container, 1.34765625 MiB max memory).
The required Journal HTTP `from` parameter was added to the reproduction script;
the original measured preflight already used real bounded queries. The temporary
second daemon/volume was removed, leaving the original UI and 630 saved chats.
label_chats.py skips the direct injection rejection with no conversation ID.
