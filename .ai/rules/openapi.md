---
name: openapi
description: Rules for editing OpenAPI specifications
globs: ["api/**/*.yaml"]
apply: by file patterns
---

# Tools
- The project uses ogen to generate Go code from the OpenAPI specification.
- After each change to the OpenAPI specification, run `make gen` to regenerate the code.

## HTTP errors

- Keep the same `default` response reference to `common.yaml#/components/responses/APIError` on every operation. This lets ogen generate one error response for handlers and clients.
- Document explicit 4xx and 5xx responses with the shared JSON `ErrorResponse` schema, including operations whose success body is empty, a stream or a download.
- Keep `error_code` and `error_message` required. Codes are stable, extensible strings. Keep existing codes and operation-specific fields compatible. Document new codes and client actions in `docs/api-errors.md`.
- Test failures through the HTTP boundary. Check status, code, client-safe message, and any required headers or optional fields. Include a wrapped private diagnostic when testing a new mapping.
