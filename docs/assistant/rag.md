# Service RAG index

[AI Assistant](../assistant.md)

When a name is unclear, `target_resolve` checks the service catalog (including unmanaged services),
GitOps runtime state, configured stacks and open alerts. If no candidate matches, it asks the service
retriever to rank the catalog. The assistant does not attach a `<service_context>` block to every turn.

Use [diagnostic tools](diagnostics.md) to check current health, tasks and logs.
[Changes](operations.md) have a separate target validation and confirmation workflow.

## Choose a retrieval mode

`assistant.model.embeddingName` controls embeddings. An omitted, empty, or whitespace-only value
disables all embedding-provider requests and selects lexical service retrieval. It no longer defaults
to the chat model. Set an explicit embedding model supported by the configured provider to enable
semantic retrieval. Existing installations relying on the old fallback must set `embeddingName`
explicitly to retain that behavior.

With embeddings disabled, startup skips the saved embedding cache and `ServiceCatalogUpdated`
does not rebuild embeddings. Saved vectors and metadata remain untouched. Re-enabling embeddings
on restart validates that cache normally. Stale entries use lexical fallback until catalog updates
refresh them. Lexical retrieval reads the current service catalog directly.

## Restore the index at startup

When `embeddingName` is non-empty, the following semantic-index lifecycle applies.

Service documents are built from the current Service Catalog. Their embeddings are stored in the
Assistant-owned `assistant_rag_embeddings` SQLite table and loaded into the in-memory semantic index
when an enabled Assistant starts. Startup only validates the current catalog against the saved model,
provider endpoint fingerprint, document format version, document hash and vector dimensions. It never
calls the embedding provider. The fingerprint is a SHA-256 hash of `assistant.model.openai.baseUrl`
with surrounding whitespace and trailing slashes removed. The URL itself is not stored in the cache.

A complete valid cache makes semantic retrieval available immediately after restart. If the cache is
empty, incomplete or logically invalid, the Assistant starts with an empty semantic index and uses the
existing lexical retrieval fallback. SQL and stored-embedding decoding errors fail Assistant
initialization instead of being treated as a cache miss.

Changing the provider endpoint invalidates the cache even if `embeddingName` stays the same. Older
cache entries without an endpoint fingerprint are also invalid. Invalid entries may remain in SQLite,
but are not loaded into the semantic index. Invalidation never triggers an embedding request itself.

## Refresh after catalog updates

`ServiceCatalogUpdated` with an empty stack refreshes the full catalog, including external
and standalone services, together with GitOps-owned entries in the final catalog.
Startup bootstrap runs alongside HTTP and the Event worker after all consumers register.
Its application queues this event atomically only when the external catalog changes.
The Assistant atomically replaces the full embedding snapshot and metadata, removes stale rows, and reuses unchanged documents. Documents include
Docker service ID, full Docker name and managed state, and never environment values. This
queued refresh can generate embeddings. Index restoration itself never calls the provider.

With a non-empty stack, `ServiceCatalogUpdated` incrementally updates only the stack named by the event. The Assistant rebuilds
the exact RAG documents for that stack and normally sends one embedding batch containing only new, changed or
invalid documents. Unchanged embeddings retain their vectors and update timestamps. The complete stack
snapshot is atomically replaced in SQLite without changing entries from other stacks. Removed services
do not require an embedding request.

After persistence, the global in-memory snapshot is assembled from the current Service Catalog and the
persisted cache. Semantic retrieval is enabled only when every current service has a valid entry with
compatible dimensions. An incomplete or logically invalid global cache clears the semantic index and
uses lexical fallback without automatically generating embeddings for missing or invalid entries in
other stacks. A later event for the affected stack can make the global snapshot complete again. Provider
or persistence failures preserve the previous in-memory snapshot, and index restoration continues to make zero
embedding-provider calls.

## Vector dimensions and legacy caches

The cache also persists the expected vector dimensions for the active model, endpoint fingerprint and
document version in `assistant_rag_metadata`. If a fresh batch changes dimensions, the subscriber requests
one additional batch containing only the target stack's previously reused documents. It retains the first
batch's vectors and commits the complete stack and new dimensions atomically. Failure of either batch,
or inconsistent dimensions between batches, preserves the previous cache and index. Other stacks' rows
remain untouched. Incompatible vectors are regenerated only on those stacks' own catalog-update events.
Until all current entries match the expected dimensions, retrieval uses lexical fallback, including after
restart. If a query embedding has different dimensions from the index, that query uses lexical retrieval.
Repeated events for an already updated stack refresh the in-memory index from the catalog and cache
without rewriting an unchanged stack or its metadata in SQLite.

Legacy caches without metadata establish expected dimensions only from mutually consistent valid entries.
Conflicting legacy dimensions use lexical fallback on startup and regenerate the affected stack on its
next catalog-update event. No provider request is made just to infer dimensions during startup.

## Metrics

`swarm_deploy_assistant_rag_embedding_documents_total{action="generated"}` and
`swarm_deploy_assistant_rag_embedding_documents_total{action="reused"}` report the document-level
provider usage and cache reuse of catalog updates without stack or service labels.
