# Webhooks

swarm-deploy can trigger reconciliation from incoming webhooks when `gitops.sync.mode` is `webhook` or `hybrid`.

Merge this fragment into your existing `gitops.sync` settings. Keep only the
authentication methods you use and mount their secret files. Send a `POST` to
the webhook listener on its own port. The default `:8082` must be free.
If your health server already uses it, choose a different webhook port and
update the published port and sender URL accordingly.

```yaml
gitops:
  sync:
    mode: hybrid
    webhook:
      enabled: true
      address: ":8082"
      path: /api/v1/webhooks/git
      maxBodyBytes: 1048576
      rateLimit:
        requestsPerSecond: 5
        burst: 10
      auth:
        - type: github
          secretPath: /run/secrets/github-webhook-secret
        - type: header
          header: X-Swarm-Deploy-Secret
          secretPath: /run/secrets/swarm-deploy-webhook
        - type: bearer
          secretPath: /run/secrets/swarm-deploy-webhook
```

## Authentication

`auth` is an explicit list of accepted authentication methods. The list uses **any-of** semantics: a request is accepted when at least one configured method succeeds.

swarm-deploy never selects an authentication method based on headers that happen to be present in the incoming request. Only methods configured by the operator are evaluated.

Supported methods:

- `github`: validates `X-Hub-Signature-256` using HMAC-SHA256 over the raw request body and the configured secret.
- `header`: compares the configured request header with the configured secret.
- `bearer`: validates `Authorization: Bearer <token>` against the configured secret.

Configure authentication explicitly through `gitops.sync.webhook.auth`.

## Rate limiting

The webhook endpoint uses a global token-bucket rate limiter.

- `requestsPerSecond` controls the refill rate.
- `burst` controls the maximum burst size.
- Requests over the limit receive HTTP `429 Too Many Requests`.

The rate limit is applied before the request body is read or authentication is evaluated.

## Request body limit

`maxBodyBytes` limits how much request body data swarm-deploy reads. Requests exceeding the limit receive HTTP `413 Request Entity Too Large`.

The default is 1 MiB.

For GitHub authentication, the body is read only to validate the HMAC signature. swarm-deploy does not parse GitHub event payloads or use `X-GitHub-Event` to decide whether to trigger reconciliation.

## Delivery result

Check both the HTTP status and the JSON field `queued`.

| Response | Meaning |
| --- | --- |
| `202`, `queued: true` | The controller queued a sync that includes a Git pull. Check the stack status for the outcome. |
| `202`, `queued: false` | The controller did not queue a sync, for example because the queue was full or the controller was stopping. |
| `503` | The controller could not persist the receipt. Check `queued` before retrying because the sync may already be queued. |

## Event history

Each persisted receipt produces a `WebhookReceived` event (category `sync`,
severity `info`) with the scheduling result in `queued`. Receipts are not
deduplicated. Requests rejected for method, rate, size or authentication
produce no receipt.

When webhooks are enabled, `GET /api/v1/stacks` includes the latest retained receipt under
`sync.last_webhook`. Overview links its timestamp to `GET /api/v1/events/{id}`. If retention has removed the
event, the direct lookup returns `404 Not Found`; no separate webhook status is persisted.
