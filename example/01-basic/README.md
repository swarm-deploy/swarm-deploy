# Deploy your first stack from Git

This example deploys a single `whoami` service from the project's public Git
repository. Use a dedicated single-node Swarm manager with access to GitHub
and Docker Hub. The controller uses the manager's Docker socket and publishes
ports 8080 and 8082. The demo needs no Git account, application secrets or API key.

From the repository root:

```sh
cd example/01-basic
# On a fresh, dedicated Docker Engine only, initialize the manager first:
# docker swarm init
docker node update --label-add swarm-deploy.data=true "$(docker info --format '{{.Swarm.NodeID}}')"
docker stack deploy --detach=false -c docker-compose.yaml swarm-deploy
```

The label pins the controller to the manager that holds its local SQLite volume.
Once the controller starts, wait for its first Git sync. Open
[basic-whoami in the UI](http://localhost:8080/stacks/basic-whoami) to see
the Git revision and deployment status. Check that the workload has one running replica:

```sh
docker stack services basic-whoami
```

Look for `basic-whoami_whoami` with `1/1` replicas. If the stack has not appeared
yet, check `docker service logs swarm-deploy_swarm-deploy`.
To try changes in a local Git repository, use the [test environment](../../testenv).

To stop the demo, remove the controller first so it stops reconciling:

```sh
docker stack rm --detach=false swarm-deploy
docker stack rm --detach=false basic-whoami
```

## Externally managed replicas

For a service whose replica count is controlled externally, configure Compose deploy
labels independently for automatic repair and replica drift detection:

```yaml
services:
  scheduled-job:
    image: example/job:1.0.0
    deploy:
      replicas: 0
      labels:
        org.swarm-deploy.service.sync.policy.selfHeal: "false"
        org.swarm-deploy.service.sync.policy.selfHeal.replicas: "false"
```

Replica drift detection stays enabled by default. Missing services are still reported;
`selfHeal=false` disables repair, while `selfHeal.replicas=false` suppresses replica
drift events and alerts. See [drift configuration](../../docs/drift.md) for policy
precedence and scheduled-service recommendations.
