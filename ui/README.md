# Swarm Deploy UI

## UI Kit

Run `npm ci` in `ui/` to install the built package from [Swarm Deploy UI Kit releases](https://github.com/swarm-deploy/uikit/releases).
Import components from `@swarm-deploy/uikit`. The app entry point registers `SwarmUI` once
and loads `@swarm-deploy/uikit/style.css` before the application styles.

To upgrade, set `UIKIT_VERSION` to the release version without the `v` prefix and run these commands in `ui/`.

```sh
UIKIT_VERSION=0.1.0
npm install "https://github.com/swarm-deploy/uikit/releases/download/v${UIKIT_VERSION}/swarm-deploy-uikit-${UIKIT_VERSION}.tgz"
npm test
npm run build
npm run test:visual
```

Commit both package files together. The lockfile records the archive integrity hash.

## Check activity tables and filters

Run the visual tests from `ui/` after installing the dependencies. They compare the
production build at 360 and 1440 px with the reviewed Chromium snapshots in
`visual/snapshots/`. The clock, locale and API responses are fixed. No cluster is needed.
Table comparisons allow up to 0.1% differing pixels for Chromium font rendering.
Filter menus use the default comparison with no differing pixels allowed.

```sh
npx playwright install --with-deps chromium --only-shell
npm run build
npm run test:visual
```

When a comparison fails, inspect the expected, actual and diff images in `test-results/`
or in the CI artifact `ui-visual-diffs`. Use the same Linux fonts as the Ubuntu CI runner.
For an intentional change, run `npm run test:visual -- --update-snapshots` and review
the changed images before committing them. Rebuild after changing application code.

## Development with the mock API

Install the UI dependencies and start Vite together with the OpenAPI mock server:

```shell
npm install
npm run dev:mock
```

Run these commands from `ui/`. Alternatively, run `make ui-mock` from the repository root.
Open the Vite URL printed in the terminal (normally <http://localhost:5173>).

The mock server reads [`api/api-server.yaml`](../api/api-server.yaml), resolves its referenced
specifications, validates requests, and creates responses from the response schemas. In mock mode
Vite proxies all `/api` requests to Scalar Mock Server at `http://127.0.0.1:4010`, so the UI code
uses the same relative URLs as it does with the real backend.

The default overview dataset contains 10 stacks and 16 related services. It includes healthy and
out-of-sync workloads, deployment metadata, Git revisions, routes, images, and synchronization
errors so the main overview states can be tested without editing the mock first. Every service
details page also receives a deterministic recent deployment history covering successful, running,
failed, and interrupted states.

To run only the mock API:

```shell
npm run mock:api
```

Generated mock endpoints are stateless unless overridden in `scripts/mock-api.mjs`.
Realtime service scaling updates the in-memory configured and desired replica counts for visual
verification; running task counts remain unchanged to represent asynchronous Swarm convergence.

Stack Details previews: `/stacks/payments` has an active stack alert, `/stacks/sandbox` has a
long alert title for responsive checks, and `/stacks/storefront` has no active alerts.
Alert fixtures respect the `stack`, `status`, and `limit` filters.
