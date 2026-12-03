# Swarm Deploy test environment

The test environment builds swarm-deploy from the current checkout, deploys two
test stacks through GitOps, and exports traces to Jaeger. Use a dedicated local
Swarm manager because the controller has access to the Docker socket.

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

### Enable the assistant

Save your OpenAI API key in `testenv/.openai-api-token` and run
`make -C testenv up ASSISTANT=1`. For another OpenAI-compatible provider,
edit the API URL and models in [swarm-deploy.assistant.yaml](swarm-deploy.assistant.yaml).
Ask the assistant which services are running in `testenv-whoami`. Run
`make -C testenv up` again to switch back to the GitOps-only configuration.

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
`docker --host unix:///var/run/docker.sock stack rm testenv-whoami testenv-valkey`
to remove the test stacks. The Compose volume keeps swarm-deploy's SQLite state
and Git checkout across restarts.
