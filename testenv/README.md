# Swarm Deploy test environment

The test environment builds swarm-deploy from the current checkout, deploys test
stacks through GitOps, starts Node Journal and Node Agent, and exports traces to Jaeger. Use a dedicated local
Swarm manager because the controller has access to the Docker socket.

This experiment branch includes intentionally failing image/init-job fixtures,
duplicate service names and an untrusted log fixture. For the isolated DinD
assistant experiment, use [experiment/README.md](experiment/README.md).
The agent collects real Docker events and cgroup/proc resource observations from
this dedicated node; swarm-deploy reads them through `cluster.journal.endpoint`.
Journal retention is 24 hours. On a multi-node Swarm, an agent is needed on each node;
this local Compose fixture covers one node.

## Start

1. Install Docker Engine with Compose v2, Git, and Make. On a dedicated local Docker
   Engine, initialize Swarm with `docker swarm init` if needed. The Makefile uses
   `/var/run/docker.sock`.
2. Run `make -C testenv up` from the repository root. This starts GitOps and
   Jaeger without an API key. Run `make -C testenv build` to build the local
   images separately.

| Endpoint | Address |
| --- | --- |
| Swarm Deploy UI | [http://127.0.0.1:8080](http://127.0.0.1:8080) |
| Health check | [http://127.0.0.1:8082/healthz](http://127.0.0.1:8082/healthz) |
| Jaeger UI | [http://127.0.0.1:16686](http://127.0.0.1:16686) |
| Jaeger MCP (Streamable HTTP) | `http://127.0.0.1:16686/api/ai/mcp/` |

Wait for `testenv-whoami` and `testenv-valkey` to appear in the Stacks page.
Check `docker --host unix:///var/run/docker.sock stack services testenv-whoami`
for a `testenv-whoami_whoami` service with `1/1` replicas.

### Enable Storage on the dedicated test node

Use a dedicated test manager. The [Storage override](compose.storage.yaml)
selects Node Journal and Node Agent 0.3.0 and mounts the host root into the
agent with `ro,rslave`. New submounts can propagate as writable. See the
[agent setup](https://github.com/swarm-deploy/node-agent/blob/v0.3.0/README.md#storage)
for the required checks.

Back up any existing metrics database and its WAL first. Node Journal migrates
the database on startup. The older journal in `compose.journal.yaml` cannot
open it afterward. Keep the override when restarting this environment.

Run this command from `testenv/`.

```sh
make up COMPOSE='docker --host unix:///var/run/docker.sock compose --project-name swarm-deploy-testenv -f compose.yaml -f compose.journal.yaml -f compose.storage.yaml'
```

The existing journal configuration enables resource metrics.
Open **Cluster → Storage** after the
first two-minute inventory. The first volume scan starts after a randomized
delay of two to five minutes. Check the inventory time separately from the
size measurement time. See [Storage](../docs/storage.md) for interpretation.

To test custom volume scan intervals, replace the pinned Node Agent image in
`compose.storage.yaml` with a build that supports the two commented scan
settings. Version 0.3.0 ignores them. Uncomment the settings and rerun the
command above. Compare successive measurement timestamps on a volume used by
a running container and one with no running containers. The two-minute
inventory schedule stays the same.

### Enable the assistant

Save your OpenAI API key in `testenv/.openai-api-token` and run
`make -C testenv up ASSISTANT=1`. For another OpenAI-compatible provider,
edit the API URL and models in [swarm-deploy.assistant.yaml](swarm-deploy.assistant.yaml).
Ask the assistant which services are running in `testenv-whoami`. Run
`make -C testenv up` again to switch back to the GitOps-only configuration.

### Check Trace Explorer without an LLM

Use a fresh local project with free loopback ports 16686, 4318 and 19090.
Run from the swarm-deploy root. This starts only Jaeger 2.23.0 and the locally
built reader. The second checkout is needed only for this optional check.

```sh
git clone https://github.com/swarm-deploy/trace-explorer.git ../trace-explorer-test
git -C ../trace-explorer-test checkout --detach 1437b15cc4657e8183eec99c8a426fe00002c3b6
docker build -t trace-explorer:testenv ../trace-explorer-test
docker compose -p trace-smoke -f testenv/compose.yaml -f testenv/compose.traces.yaml up -d trace-explorer
export TRACE_LIVE_GRPC=127.0.0.1:19090
TRACE_LIVE_OTLP=http://127.0.0.1:4318 go -C ../trace-explorer-test test ./cmd/trace-explorer -run '^TestJaegerLive$' -count=1 -v
go test ./internal/modules/assistant/application/chat -run '^TestTraceExplorerLive$' -count=1 -v
docker compose -p trace-smoke -f testenv/compose.yaml -f testenv/compose.traces.yaml down
```

The first test sends two synthetic checkouts to Jaeger via OTLP HTTP. The
second uses scripted model calls and a synthetic Swarm log. Real tools find
both candidates through gRPC, follow the HTTP 500 log to the failing trace and
read only the PostgreSQL span for the NOT NULL violation. The test checks
that SQL reaches the model and the tool call persists in chat history. A
follow-up uses the inspected IDs to read the same span again. The reader queries
Jaeger on port 16686. Keep gRPC private because it also permits raw reads.

For interactive use, uncomment the `integrations` block in
[swarm-deploy.assistant.yaml](swarm-deploy.assistant.yaml), configure the
assistant token as above and run from `testenv/` on a dedicated Swarm manager.

```sh
make up ASSISTANT=1 COMPOSE='docker --host unix:///var/run/docker.sock compose --project-name swarm-deploy-testenv -f compose.yaml -f compose.journal.yaml -f compose.assistant.yaml -f compose.traces.yaml'
```

### Inspect traces

To use Jaeger from a local Codex agent, add this to its MCP configuration:

```toml
[mcp_servers.jaeger]
url = "http://127.0.0.1:16686/api/ai/mcp/"
```

Search for the `swarm-deploy` service in Jaeger after a sync or a UI request.
Jaeger retains up to 10,000 traces in memory until the container restarts.

## Change the test stacks

Edit the manifests under [gitops](gitops), then run `make -C testenv seed-git`.
This commits the changes to the generated local Git repository that swarm-deploy
polls every five seconds. Running `up` also seeds the repository.

## Stop

Run `make -C testenv down` to stop the Compose services. Then run
`docker --host unix:///var/run/docker.sock stack rm testenv-whoami testenv-valkey testenv-other testenv-broken testenv-init testenv-injection testenv-cron`
to remove the test stacks. The Compose volume keeps swarm-deploy's SQLite state
and Git checkout across restarts.


## Optional Cron Controller

Cron is disabled by default. To enable it on a trusted internal network, deploy
a reachable Cron Controller and set `cron.endpoint`. Realtime requires a
controller that supports `StartServiceRun` and `ListServiceRuns`:

```yaml
cron:
  endpoint: cron-controller:9443
```

To enable mutual TLS instead of plaintext gRPC, also configure the controller's
gRPC TLS listener and mount the server CA bundle, client certificate chain, and
client private key into the Swarm Deploy service as Docker secrets. The server
name must match the controller certificate's DNS SAN, and the client certificate
needs client authentication usage and the DNS identity required by the
controller:

```yaml
cron:
  endpoint: cron-controller:9443
  tls:
    serverName: cron-controller
    caFile: /run/secrets/cron-ca
    certFile: /run/secrets/cron-client-cert
    keyFile: /run/secrets/cron-client-key
```

Mount the secrets on the Swarm Deploy service with matching targets.

```yaml
services:
  swarm-deploy:
    secrets:
      - cron-ca
      - cron-client-cert
      - cron-client-key

secrets:
  cron-ca:
    external: true
  cron-client-cert:
    external: true
  cron-client-key:
    external: true
```

Create these external secrets from your own CA bundle and client credentials.
Both checked-in Swarm Deploy configuration fixtures can run with Cron disabled.
