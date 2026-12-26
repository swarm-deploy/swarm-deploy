# Compose support in Docker Swarm

Use the Compose file named by `stacks[].composeFile` in your
[GitOps repository](reconciler.md). Build and publish the image before
deployment. swarm-deploy reads `image` and rejects `build`. For private
images, configure [registry authentication](registry-authentication.md)
on the controller.

## Files and environment

Commit the Compose file and its `env_file`, config and secret files together.
Paths to these files are relative to the Compose directory. They can reach
other directories in the same repository. Absolute file paths, absolute
symlink targets and paths escaping the repository fail validation. Bind
mounts follow [different rules](#volumes-and-bind-mounts).

In this Compose fragment, commit both env files beside the manifest.

```yaml
services:
  api:
    image: registry.example.com/api:1.0
    env_file:
      - default.env
      - production.env
    environment:
      LOG_LEVEL: debug
```

Later files override earlier files. Explicit `environment` values win, so
`LOG_LEVEL` is `debug` even if both files set it. For one file, use
`env_file: production.env` or a one-item list.

- Use `KEY=value` in env files and list-form `environment`. Use `EMPTY=` for
  an empty value. A bare key such as `TOKEN` is rejected. A null value in
  an `environment` mapping becomes an empty string.
- Compose values such as `$VAR` and `${VAR:-default}` stay literal. They
  never read the controller's environment. Quotes and escapes in env file
  values also stay literal.
- Put container labels under `labels` and service labels, including
  [sync policy overrides](drift.md), under `deploy.labels`.

## Commands and health checks

A scalar `command` or `entrypoint` is split into arguments using shell-style
quoting. Invalid quoting fails during loading. Lists preserve argument
boundaries. To run a pipeline or expand a variable inside the container,
start a shell explicitly. This fragment requires an image with `/bin/sh`.

```yaml
services:
  check:
    image: busybox:1.36
    environment:
      APP_ENV: production
    command: ["/bin/sh", "-c", "echo $APP_ENV"]
    deploy:
      mode: replicated-job
      restart_policy:
        condition: none
```

A scalar `healthcheck.test` runs as `CMD-SHELL`. Lists accept `CMD`,
`CMD-SHELL` or `NONE`. Set `disable: true` only when `test` is absent.
Other settings include `interval`, `timeout`, `retries`, `start_period` and
`start_interval`.

## Service options

| Area | Supported fields and limits |
| --- | --- |
| Process | `user`, `working_dir`, `hostname`, `init`, `tty`, `stdin_open`, `stop_signal` and `stop_grace_period` |
| Container | `read_only`, `sysctls`, `ulimits` (single value or soft/hard), `oom_score_adj` (−1000 to 1000), `cap_add` and `cap_drop` |
| Security | `security_opt` for no-new-privileges, AppArmor and a seccomp profile |
| Name resolution | `dns` and `dns_search` as a string or list, `extra_hosts` as a mapping or list |
| Windows | `isolation` (`default`, `process` or `hyperv`) and `credential_spec` with exactly one of `config`, `file` or `registry` |
| Logging | `logging.driver` and `logging.options`. Options require a driver. |
| Placement | `deploy.placement.constraints`, spread preferences and `max_replicas_per_node` |
| Resources | CPU and memory limits and reservations, `limits.pids` and discrete `reservations.generic_resources` under `deploy.resources`. PID reservations, device reservations and generic resource limits are unsupported. |
| Rollout | `deploy.update_config` and `deploy.rollback_config`. Each defaults to parallelism 1 when present. Explicit 0 is preserved. |

Capability names such as `net_admin` and `CAP_NET_ADMIN` are equivalent.
`RESET` is discarded, `ALL` replaces its list and an addition takes priority
over a matching drop.

**`depends_on` and `privileged` have no effect.** Each produces a warning in
the controller logs. Services have no dependency startup order. Use retries
in the application for dependencies that may still be starting. For work
that must complete before rollout, use [Init Jobs](init-deploy-jobs.md).

Unknown service options fail validation. Compose `version` and `x-*` metadata
are accepted. swarm-deploy interprets its own extensions, including
[`x-swarm-deploy-release`](release-management.md).

### Service security options

On Linux, omit `security_opt` or use `security_opt: []` to keep Docker defaults.
Each setting requires Docker Engine API 1.44 or later (Docker Engine 25+).
If the controller negotiates an older API or pins one with `DOCKER_API_VERSION`,
swarm-deploy refuses to create or update the service.

This partial example assumes a profile in the same repository.

```yaml
services:
  worker:
    image: alpine
    security_opt:
      - no-new-privileges
      - seccomp=./profiles/worker.json
```

- `no-new-privileges` (or `no-new-privileges=true`) prevents processes from
  gaining privileges when executing a program.
- `seccomp=<path>` loads a JSON object with a nonempty `defaultAction` from
  the Compose revision. Use a relative path under the Compose directory.
  An unreadable or malformed file stops deployment. Docker validates the
  syscall rules. Changing the profile contents updates services that use it.
  Moving the file without changing its contents does not trigger a deployment.
  The profile is visible in the Swarm service spec. Keep secrets out of it.
- **`apparmor=unconfined` disables Docker's AppArmor profile for the service.**
  This removes a layer of host protection. Named profiles are unsupported.

Use each option once. The separator can be `=` or `:`. Null entries, unknown
options and `seccomp=unconfined` fail validation. Upgrade the controller before adding
these settings and verify the resulting task on the target Linux nodes.

## Modes and restarts

| `deploy.mode` | How to configure it |
| --- | --- |
| `replicated` (default) | Use `deploy.replicas` for the desired count, including zero. See [externally managed replicas](drift.md#replica-ownership-during-deployments) for schedulers. |
| `global` | Omit `deploy.replicas`. Swarm places tasks on eligible nodes. |
| `replicated-job` | `deploy.replicas` sets both the total completions and the concurrency limit. |
| `global-job` | Omit `deploy.replicas`. With no observable target tasks, verification waits until tasks appear or the deployment times out. |

Use `deploy.restart_policy.condition` to choose `none`, `any` or
`on-failure`. Optional settings include `delay`, `max_attempts` and `window`.
Even an empty `deploy.restart_policy` overrides service-level `restart`.

| Fallback `restart` | Effective policy |
| --- | --- |
| `always`, `unless-stopped` | `any` |
| `on-failure`, `on-failure:N` | `on-failure` with the optional retry count |
| `"no"`, empty or omitted | Swarm defaults. To disable restarts explicitly, use `deploy.restart_policy.condition: none`. |

Swarm retries tasks within a job. swarm-deploy checks completion for the
current job execution. An unreplaced failed task can fail verification with
`condition: none`. For replicated jobs, this also applies after a finite
`max_attempts` is exhausted without a positive restart window.
[Retrying a failed deployment](reconciler.md#retry-a-deployment) can start
a new job execution. A regular sync leaves a completed, unchanged job alone.

## Networks and published ports

swarm-deploy creates missing stack networks referenced by selected services
or their Init Jobs, including the implicit `default` network. A stack-owned
network keeps its existing settings. To change immutable settings, create a
network under a new name and migrate the services. A name collision with a
network owned by another stack fails deployment.

For an existing shared network, use `external: true` without creation options.
The network must exist before deployment. You can create it through
[managed network definitions](networks.md). The following Compose fragment
assumes a Swarm network named `shared-backend`.

```yaml
services:
  api:
    image: registry.example.com/api:1.0
    networks: [backend]
networks:
  backend:
    name: shared-backend
    external: true
```

- Networks support `name`, driver and options, labels, `internal`,
  `attachable` and IPAM (driver, options, subnet, range, gateway and
  auxiliary addresses). Service attachments accept aliases and driver
  options. Static service IPs and IPv6 network options are unsupported.
- The predefined external networks `host` and `none` are exceptions to
  the Swarm scope requirement. Local bridge networks are unsupported.
- `ports` accepts TCP (default), UDP and SCTP. Short port ranges must
  have matching lengths when both ends are ranges. Target-only ranges
  are allowed. Omit `host_ip` and `app_protocol`.
- Published ports default to `mode: ingress`. With
  `deploy.endpoint_mode: dnsrr`, use `mode: host` for published ports.
  The other supported endpoint mode is `vip`.

## Volumes and bind mounts

Mount targets must be unique absolute paths. Named volumes use
`<stack>_<volume>` unless you set `name` or use an external volume.
Ordinary volumes are local to the node running the task. swarm-deploy
does not migrate data or prune volumes. External volumes cannot specify
creation options.

- `./data:/data` resolves the source relative to the Compose directory
  in the controller's checkout. The resulting absolute path must exist
  on every eligible Swarm node. GitOps does not copy that directory to
  workers. Use an absolute host path for data provisioned on the nodes.
- `data:/data` refers to a named volume. Declare `data` under top-level
  `volumes`. Anonymous volumes, driver options, labels, `nocopy` and
  `subpath` are supported.
- Mount options include read-only access, consistency and bind propagation.
  Host path creation, SELinux short modes and `image`, `cluster` and
  `npipe` mounts are unsupported.
- Use `tmpfs` as a string or list with `size`, `mode`, `ro` or `rw`, or
  use a long-form tmpfs mount with size and mode.

## Configs and secrets

By default, a config mounts at `/<alias>` and a secret at
`/run/secrets/<alias>` on Linux. Use long syntax to set `target`,
numeric `uid` and `gid` (both default to `0`) and `mode` (default `0444`).
See [Init Job mounts](init-deploy-jobs.md#networks-and-files) for inherited
files, and [rotation and age encryption](secrets-rotation.md) for changing
file contents.

## Upgrade checks

Check services that used different capability spellings or
environment keys, labels and resource names such as `Keys`, `Map` and
`env_file` that older releases ignored. These services may deploy once and
run their Init Jobs again.
