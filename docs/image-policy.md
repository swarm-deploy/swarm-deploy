# Image policy

Image policy rules reject a stack before deployment when a service or an `x-init-deploy-jobs` entry uses a disallowed image reference.
They are optional and live under the synchronization policy:

```yaml
gitops:
  sync:
    policy:
      image:
        tag:
          required: true
          no_latest: true
          only_sha: false
```

- `required` requires an explicit tag or digest.
- `no_latest` rejects untagged references and explicit `:latest`, including tagged digest references such as `image:latest@sha256:...`. Digest-only references remain valid.
- `only_sha` requires a digest reference such as `image@sha256:...`.

All rules are disabled by default. Restart swarm-deploy after changing
the policy. To require an exact image identity, set `only_sha: true`.
Moving a tag in the registry alone does not [trigger a rollout](reconciler.md#service-revisions-and-targeted-execution).

A violation stops deployment before an attempt starts. Check the stack's
`sync_failed` alert for the affected service, image field and, when applicable,
Init Job name. Correct all reported references in Git. A successful sync
resolves the alert. Repeated failures update the same alert without sending
another opening notification.
