# Docker Registry Authentication

Make the registry credentials available **inside the swarm-deploy
container**. A login on the host alone is insufficient. swarm-deploy
uses these credentials for service images, [Init Jobs](init-deploy-jobs.md)
and registry version lookups.

## Recommended setup

Mount Docker `config.json` as a Docker Secret in the controller service.
Use this fragment when deploying the controller from a local Compose
file. Replace `<version>` with the desired release tag.

```yaml
services:
  swarm-deploy:
    image: swarmdeployorg/swarm-deploy:<version>
    environment:
      DOCKER_CONFIG: /run/secrets
    secrets:
      - source: registry_auth_config
        target: config.json

secrets:
  registry_auth_config:
    file: ./secrets/docker-config.json
```

The controller reads `/run/secrets/config.json`. Use a Docker configuration
with [inline credentials](#limitations). A login saved only in a credential
helper will not work. **Keep the copied file out of Git.** To prepare it
in the local deployment directory, run the following commands.

```sh
docker login registry.example.com
mkdir -p ./secrets
cp ~/.docker/config.json ./secrets/docker-config.json
```

Docker Swarm secrets are immutable. Updating the source file leaves
running tasks on the old secret. Create a new secret and update the
controller service to use it. For short-lived tokens, consider the
bind mount below. swarm-deploy does not renew expired tokens.

## Alternative: read-only bind mount

For installations where credentials are refreshed on the Swarm manager, mount the containing directory read-only:

```yaml
services:
  swarm-deploy:
    environment:
      DOCKER_CONFIG: /run/registry-auth
    volumes:
      - /root/.docker:/run/registry-auth:ro
```

Replace `config.json` atomically within the mounted directory (write a temporary file, then rename it).
The container sees the new directory entry on its next lookup. Mounting the individual file instead
would pin the old inode and can hide atomic replacements.

The directory and file must exist on every node where the swarm-deploy task may be scheduled. If the service is constrained to one
manager node, it only needs to exist on that node.

## `DOCKER_AUTH_CONFIG`

Alternatively, set `DOCKER_AUTH_CONFIG` to a Docker configuration JSON
string with inline `auths` entries. Credentials in environment variables
can be exposed through service inspection. Prefer a mounted file.
Restart or recreate the service after changing this variable.

## Lookup order

Registry authentication is loaded in this order:

1. `DOCKER_AUTH_CONFIG`, when set;
2. `$DOCKER_CONFIG/config.json`, when `DOCKER_CONFIG` is set;
3. `$HOME/.docker/config.json`.

For containerized swarm-deploy installations, explicitly setting `DOCKER_CONFIG` is recommended so the credential
location is deterministic.

## Limitations

Only inline entries in `auths` are supported (including `auth`, `username`/`password`,
and `identitytoken` fields). Docker CLI credential helpers configured with `credsStore`
or `credHelpers` are **not** supported. A `config.json` containing only helper
references does not provide usable registry credentials to swarm-deploy. Use a
`config.json` with inline `auths` entries or `DOCKER_AUTH_CONFIG` instead.

Without a file or environment setting, anonymous pulls are possible.
An unreadable or malformed configuration causes an error.

## When services receive new credentials

For file-based credentials, replace `config.json` atomically. The next
lookup reloads it when the file identity, modification time or size changes.
An unchanged GitOps sync can then update the credentials of matching live
services without restarting tasks, running Init Jobs or creating a deployment.

- Once the controller has supplied credentials, removing them tells Docker
  to use anonymous access. Starting the controller with no credentials leaves
  existing service credentials in place. Configured credentials are refreshed
  after a restart.
- A failed refresh is retried on later syncs. Successful updates on other
  services stand. [Paused services](reconciler.md#pause-sync-policy), active
  rollouts and services with drift may have to wait.

**Plan for jobs before revoking old credentials.** Updating credentials
alone could rerun completed tasks. For `replicated-job` and `global-job`,
swarm-deploy waits for an intentional update or a retry that already requires
a write. The same restriction applies to services with restart condition
`none` or `on-failure`, or a finite restart limit. An ordinary replicated
service can also refresh safely at zero replicas. Until then, newly
scheduled tasks may still use the previous credentials.
