# CLI (`sd`)

`sd` is a lightweight command-line tool for validating `swarm-deploy` config files before deployment.

From the swarm-deploy repository root, install the CLI with the Go version specified in [go.mod](../go.mod).

```bash
go install ./cmd/sd
```

## Run

With the Go binary directory on your `PATH`, try the bundled test configuration.
Copy it alongside the stack and Compose files in a temporary directory so the CLI can find them.

```bash
dir=$(mktemp -d)
cp testenv/swarm-deploy.yaml testenv/gitops/*.yaml "$dir/"
sd lint "$dir/swarm-deploy.yaml"
```

Expect `Found 7 stacks, 0 networks, 7 services`. The example includes a deliberately
missing image. Linting does not pull images or deploy services.

## Command reference

### `lint [configPath]`

Run `sd lint` to check `./swarm-deploy.yaml`, or pass a path to another runtime configuration.
The CLI checks local files without fetching Git. For relative stack and network paths,
it looks in `.swarm-deploy/repo/` under the configuration directory first, then in
the configuration directory itself. It resolves relative Compose paths from the
configuration directory.

**Check the reported counts.** Missing stack or network definition files can yield
a successful result with zero entries. Only stacks that were loaded have their
referenced Compose files checked. A successful lint does not verify that
`assistant.model.openai.apiTokenPath` points to a readable token file.

Typical error messages:

- `Config is invalid: ...`
- `Compose file <path> is invalid: ...`

## Exit status

- `0` - validation passed for the files loaded.
- Non-zero - validation failed or command usage error.
