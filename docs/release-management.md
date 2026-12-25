# Release Management

Release Management records meaningful, service-scoped descriptions of what was deployed. It is disabled by default:

```yaml
releaseManagement:
  enabled: false
```

Enabling it starts a durable projection of existing deployment lifecycle events, enriches successful deployment notifications, and exposes the read-only `release_list` and `release_get` assistant tools. Disabling it leaves existing notifications unchanged and does not offer those tools. Compose parsing and desired-snapshot persistence remain enabled in both modes so digest semantics never depend on a feature flag.

## Compose contract

Release metadata belongs to the service it describes:

```yaml
services:
  api:
    image: registry.example.com/app/api:1.42.0
    x-swarm-deploy-release:
      source: github
      external_id: greenpeople1/api@1.42.0
      revision: 8fa3b29c
      author: artem
      body: |-
        ## What changed

        - Added a new authentication flow
        - Fixed expired-session handling
```

`source`, `external_id`, `author`, and `body` are required strings. `body` is bounded to 256 KiB; source, external ID, and author are bounded by Unicode character count. The full body is stored as untrusted external Markdown. It is data, not a Go template or an instruction to the assistant.

The optional `revision` string identifies the application commit (up to 64 characters). Service deployment history returns it as `application_revision` alongside the GitOps `commit`. Each deployment keeps its own value even when a release tag is reused.

The descriptor is stored beside the effective Compose definition in each Deployment's desired snapshot. It is not a field of `compose.Service`, is not converted to a Docker `ServiceSpec`, and is excluded from canonical Compose, whole-stack deployment digest, per-service digests, change selection, and semantic comparison fields. The raw source-file digest can change because the Compose text changed. Consequently, changing only revision, author or body can trigger reconciliation but does not create a Deployment; the persisted Release is refreshed on the next actual Deployment with the same release identity.

Ordinary `x-*` extensions keep their existing ignored behavior. Release metadata is round-tripped by `compose.File.MarshalYAML`. Extraction and validation respect YAML aliases and root merges, including an aliased `services` block and explicit overrides of merged services.

## Identity and Deployment links

A Release identity is:

```text
stack_name + service_name + source + external_id
```

One Release therefore always describes exactly one stack/service pair. The same upstream release deployed to `stage/api` and `prod/api` produces two swarm-deploy Releases. A Release can be linked to multiple Deployments, such as its initial rollout and later configuration fixes. A multi-service Deployment can in turn link to multiple Releases. Release Management does not copy Deployment status, commit, Attempts, or diagnostics and is not a source of truth for deployment state.

The projection is a durable DB subscriber external to the Deployments module and consumes the existing `DeploySuccess`, `DeployFailed`, and `DeployInterrupted` events. Its database changes commit atomically with the Outbox acknowledgement; it is not a `dispatcher.External` network-I/O consumer. It loads release metadata through the public Deployments desired-state reader using `deployment_id`; it does not serialize Compose into the Outbox or read Deployments tables directly. Only services named by the event are linked, so metadata for an unchanged service is never mixed into a targeted Deployment.

swarm-deploy does not call GitHub or another release API to obtain the body. The body is snapshot data delivered through rendered Compose.
