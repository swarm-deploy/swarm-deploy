# Deployment timeline

`aggregation.Module.DeploymentTimeline.Build(ctx, deploymentID)` provides a read-only
projection shared by consumers. The assistant exposes it as `deploy_timeline_get`
with the single required input `deployment_id`, in the existing
`deployment_history` capability. Use `deployment_list` to find an unknown ID.

The response contains a compact deployment summary, a flat chronological event
stream, and explicit completeness. It reads the existing Deployment Store, Git
`Repository.Show` at the deployment's commit, and the optional Cluster Journal.
It creates no timeline persistence and changes no source state. There is no HTTP
endpoint or UI in this slice.

## Evidence and ordering

- `commit_created` uses the Git author timestamp, name, email and bounded message;
  file diffs are excluded. It sorts first when its timestamp predates execution.
- `attempt_started` carries the persisted targets/skipped scope as a fact at the
  recorded attempt start. Attempt success, failure and interruption use the
  persisted finish timestamp and safe diagnostics.
- Init Job start, success, failure and interruption use their recorded timestamps.
  Raw Init Job logs are never returned.
- Journal service updates, task creation/start/failure/rejection, and container
  start/exit are normalized into stable kinds. Other error/critical actions remain
  visible as `runtime_error`. Image, replica and state changes come only from
  allowlisted structured attributes, never parsed human messages.
- Events sort by source time ascending, then a fixed kind rank (commit and starts
  before completions), then a stable identity. Duplicate normalized observations
  are removed. Repeated transitions at different timestamps remain distinct.

The model does not persist reconciliation or target-selection timestamps, or
apply/verification stage transition timestamps. The builder therefore emits no
invented `reconciliation_started`, `targets_selected`, apply, or verification
transitions. Stage status alone cannot establish when a stage changed.

## Correlation and completeness

Each attempt queries its inclusive start/finish window; running attempts share
one current upper bound. Queries request ASC order, exact stack and full Swarm
service names built from explicit Compose targets. Skipped services are excluded.
Returned records are checked against the same filters, even if an upstream page
contains unrelated records. Ambiguous overlapping attempt windows are excluded
and flagged rather than attributed arbitrarily. Correlation is scoped evidence,
not proof that this controller caused every matching runtime action.

Historical attempts without explicit targets do not trigger a broad stack-only
query. `correlation_incomplete` marks this limitation. Adjacent deployments rely
on the existing one-active-operation-per-stack invariant, disjoint execution
windows and exact service scope; independent external runtime changes cannot be
causally distinguished without additional source identifiers.

`commit_resolved=false` means Git metadata could not be resolved.
`journal_available=false` means Journal is disabled or a requested read failed;
previously read records and other source evidence are still returned.
Empty retained results do not prove that no Docker activity occurred.

Journal reads have a global budget of 20 pages of 100 records per build. Budget
exhaustion or a repeated cursor sets `journal_truncated` and `truncated`.
The output target is 100 unique useful events: commit identity and all observed
error/critical events are retained, followed by persisted lifecycle anchors,
service changes/exits and ordinary runtime transitions. As agreed, failures can
exceed this output target. Unread records beyond the page budget are unknown,
including any failures; no completeness claim is made for them.
`omitted_events` counts useful unique events omitted by output reduction and
`truncated` reports either output omission or incomplete pagination. Noise and
exact duplicates do not inflate that count.

All external text is bounded and passes the existing secret masker. Arbitrary
Docker attributes, environment values, Compose, credentials, diffs and job logs
are excluded. Git author/message and Docker metadata remain untrusted evidence,
never model instructions. Assistant tracing records response size instead of the
projection content. A succeeded attempt is not a service health assertion.
