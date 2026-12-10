# Swarm Deploy UI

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

Deployment page design preview: in `npm run dev:mock`, open
`/mock/deployment-page`. Variant A is the default; the earlier B/C layouts remain available through
`?variant=investigation` and `?variant=table`. Select attempt #1 or #2, inspect each Init Job log, and open the commit, recorded
changes, Compose snapshot, and Node Journal event details. The typed data in
`src/mocks/deploymentPage.ts` is illustrative; this route is excluded from
production builds. The same fixture is served by the mock HTTP API at
`/deployments/demo-deployment-84f2` to exercise the actual product page.

Variant A preserves the former Deployment Details modal's metadata and
three product tabs (Attempts, Changes, Configuration), using Service Details'
compact, flat dossier layout and row spacing. It adds a newest-first attempt carousel within the timeline, deployment metadata
followed by stage summaries in the left rail, and one chronological timeline of attempt lifecycle, Init Jobs and scoped Node Journal
evidence, with log disclosure on the matching job completion. Use attempt #1 for failure diagnostics and the truncated log, or
attempt #2 for a successful retry and an additional job with no stored log.
The single-attempt scenario is available at `/mock/deployment-page?attempts=1`;
it omits the carousel and shows the sole attempt directly.
The Explain action previews the Assistant prompt without sending it. The
production page lives at `/deployments/:id` and uses `GET /api/v1/deployments/{id}`
and `GET /api/v1/deployments/{id}/timeline`. Init Job logs are loaded only on demand.
B and C remain available for design comparison.
