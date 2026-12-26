# Docker CLI differential tests

Run `make test-compatibility` from the repository root, or
`go -C tools/compatibility test ./...`.

This separate Go module pins the independent Docker CLI loader and converter in
[go.mod](go.mod). The application module does not import the CLI loader/converter
or add a Docker CLI executable. The tests require no daemon or registry.
CI and `make check` run them.

[The fixtures](differential_test.go) compare application specifications for
commands, ports, credentials, resources, jobs and restart policies. Preserve the
intentional differences documented in [Compose support](../../docs/compose-converter.md).

- Repository values stay literal. A bare environment key fails validation
  and a null mapping value becomes an empty string.
- The pinned CLI loads service-level `tmpfs` but omits those mounts during
  conversion. swarm-deploy applies the mounts.
- The CLI's v3.8 schema rejects `oom_score_adj`. swarm-deploy accepts it.

## Real Swarm checks

Use a disposable Swarm. The following command runs the opt-in suite from the
repository root and creates real services and resources.

```sh
SWARM_DEPLOY_E2E=1 go test -count=1 -timeout=10m -v ./e2e
```

- [Stack compatibility](../../e2e/resource_reconciler_test.go) checks unchanged
  tasks, forced updates, rollout recovery and network reuse. Set
  `SWARM_DEPLOY_E2E_REGISTRY` to a pushable registry prefix reachable from
  Swarm nodes to include mutable-tag checks.
- [Job recovery](../../e2e/job_recovery_test.go) uses local bind mounts and
  requires a single-node Swarm. Set `SWARM_DEPLOY_E2E_JOB_NETWORK` to reuse
  an existing Swarm-scoped network. To run just the retry and recovery
  scenario, append `-run '^TestRealSwarmJobFailureRetryAndRecovery$'`.
- [Encrypted secrets](../../e2e/age_secrets_test.go) checks file contents,
  reuse, rotation and cleanup in services and Init Jobs.

Windows credentials and isolation have conversion coverage only. Runtime
verification requires a compatible Windows Swarm node.
