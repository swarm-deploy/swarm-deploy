# Config and secret rotation

Docker stores config and secret contents as immutable data. A file change in Git
can leave services using the previous value. Enable [name rotation](#name-rotation)
to give changed content a new Docker object. Use [age encryption](#age-encrypted-secrets)
to protect secret files in Git. These settings work independently.

## age-encrypted secrets

This Compose fragment mounts the decrypted file at `/run/secrets/db_password`.

```yaml
services:
  database:
    image: postgres:17
    environment:
      POSTGRES_PASSWORD_FILE: /run/secrets/db_password
    secrets:
      - db_password
secrets:
  db_password:
    file: ./secrets/db_password.age
```

File paths in GitOps Compose manifests are resolved relative to the source Compose
file within the same Git revision. Absolute paths and paths escaping the repository
are rejected. Only file-backed Secrets with the `.age` extension are decrypted;
Configs and other secret files retain their existing behavior. External Secrets are reused unchanged. A secret
file cannot be combined with an external secret driver.

Mount an age identity file into swarm-deploy and set its path in the runtime
configuration as shown in this fragment.

```yaml
gitops:
  secrets:
    age:
      identityFile: /run/secrets/swarm_deploy_age_identity
```

The file uses the native age identity format: one private identity per line,
with optional blank lines and `#` comments. Binary and ASCII-armored age files
are supported. SSH identities, passphrase-encrypted identities and age plugins
are not supported. Provision the identity file separately from the manifests
repository; do not commit private keys alongside the encrypted files. The file
is read when swarm-deploy loads its configuration; restart after replacing it.

Deploy through swarm-deploy. Running `docker stack deploy` directly on
the original Compose file would mount ciphertext. The controller decrypts
the file in memory and checks it even when the Docker secret already
exists. A missing identity, invalid ciphertext or decrypted payload over
500 KiB blocks deployment. Check the mounted key and the encrypted file
at the deployment commit.

Rotation uses the encrypted bytes. Re-encrypting the same plaintext can
therefore create a new secret and trigger a rollout. With rotation off,
swarm-deploy reuses an existing secret under the same name.

## Name rotation

Merge this fragment into the runtime configuration and restart swarm-deploy.
Rotation and automatic cleanup are both off by default. **Enabling cleanup
allows swarm-deploy to delete older, unused objects.** Review the retention
settings before enabling it.

```yaml
gitops:
  resourceRotation:
    enabled: true
    hashLength: 8
    includePath: false
    cleanup:
      enabled: true
      interval: 4h
      keepLast: 2
      minAge: 1h
```

Rotated names have the form `<stack>-<alias>-<hash>`. The suffix defaults
to the first eight characters of the content's SHA-256 digest. With
`includePath: true` the path hash follows the content hash. A suffix of
64 characters or fewer still depends only on content. A path-only rename
therefore keeps the same name at the default length.

After changing a file, check the service's config or secret name and
[deployment status](reconciler.md#read-deployment-history). A new object
can exist even if the rollout failed.

To reuse a non-external secret, swarm-deploy checks that its
`com.docker.stack.namespace` label matches the stack. A missing or
conflicting owner blocks deployment.

**Keep custom labels in Compose under `secrets.<name>.labels`.** When a
deployment reuses a stack-owned secret, swarm-deploy replaces its labels
with those from Compose plus the labels it manages automatically. This can
remove labels added by hand even when the contents stay the same and
rotation is off.

For a separately provisioned secret, set `external: true` and use its
existing Docker name. External secrets keep their labels.

Compose configs may also provide inline `content` instead of `file`:

```yaml
configs:
  app:
    content: |
      log_level: info
```

Inline config text is used literally, without interpolation from the controller
environment. It cannot be combined with `file` or `external: true`. Rotation
hashes the inline bytes without a path component, regardless of `includePath`.
As with file-backed configs, deployment history records only the content
fingerprint. With rotation disabled, an existing immutable config is reused.

## Cleanup

The example uses the default retention settings. Cleanup requires rotation.
It runs periodically for idle stacks (default `4h`) and can also run after a
deployment attempt or a manual sync.

A generation stays protected while any of these conditions hold.

- It is the current desired object or a service still references it in
  the current or previous specification used for rollback.
- It is younger than `minAge` (default `1h`).
- The alias still exists in Compose and the generation is among its
  newest `keepLast` objects (default `2`).

Removing the alias removes the `keepLast` protection. Other protections
still apply. Cleanup only considers objects with matching stack ownership
and `org.swarm-deploy.rotation.*` labels. It leaves external objects,
driver-backed secrets and older objects without rotation labels alone.

If ownership or references are uncertain, cleanup skips deletion. If Docker
rejects removal, check the controller log. The deployment keeps its result
and the next cleanup checks the object again.
