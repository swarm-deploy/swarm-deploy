# Release Management

Use `x-swarm-deploy-release` to record the application revision and release
notes for a service. The GitOps repository commit and the application commit
can be different. Changing only release metadata does not start a deployment.

## Add a release to Compose

Have your release process put the metadata on the service it describes.
swarm-deploy reads the supplied text directly. It does not fetch release
notes from GitHub.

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

| Field | Value | Limit |
| --- | --- | --- |
| `source` | Required source name | 64 characters |
| `external_id` | Required release identifier in that source | 512 characters |
| `revision` | Optional application commit | 64 characters |
| `author` | Required author name | 256 characters |
| `body` | Required Markdown release notes | 256 KiB |

Use strings for all fields. Quote numeric-looking revisions and IDs.
Release notes are stored as supplied. Keep secrets out of them.

After deploying the service, check the [service deployment history](reconciler.md#read-deployment-history).
The API returns `application_revision` alongside the GitOps `commit` when
a revision was supplied. Each deployment keeps its own value, even if a
release tag is reused. This works with Release Management disabled.

## Enable release lookup and notifications

Add this fragment to the runtime configuration and restart swarm-deploy.
Release Management defaults to disabled.

```yaml
releaseManagement:
  enabled: true
```

When enabled, the assistant can use [`release_list` and `release_get`](assistant/tools.md#extended-tools)
if permitted. [Successful deployment notifications](notifications.md#template-api)
can include a release excerpt for each targeted service.

A release is identified by its stack, service, `source` and `external_id`.
Deploying the same release to `stage/api` and `prod/api` creates two records.
A later configuration change for `prod/api` can link a new deployment to
the same release and refresh its description.

Only targeted services contribute release links. Failed and interrupted
deployments can also be linked. Check the deployment status to see whether
the rollout succeeded.
