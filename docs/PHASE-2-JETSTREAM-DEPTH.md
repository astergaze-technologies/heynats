# Phase 2: JetStream depth, step by step

The third phase of [ROADMAP.md](ROADMAP.md#phase-2-jetstream-depth), broken into small steps that ship one at a time.
Same rules as [Phase 1](PHASE-1-OBSERVE-DEBUG.md): **one branch, one PR, tested, checked, merged** before the next one starts.

**Goal of the phase:** HeyNATS stops being a viewer for JetStream and becomes the place to run it: every stream, consumer, KV bucket and object store can be created, inspected, changed and removed from the UI, safely, and big streams and buckets stay fast.

**Phase is done when** (from the roadmap):
- Every JetStream resource (stream, consumer, KV bucket and key, object store and object) can be created, viewed, edited and deleted from the UI, each change with a preview.
- Large streams and buckets stay fast: a 1M-message stream and a 100k-key bucket open and page within the budgets in step 22.

## Where we start
What exists today, so each step says what it replaces:

| Area | Today | Gap |
|---|---|---|
| Streams | List, create (own `StreamConfig` with 16 fields), info, delete | Creating drops every other setting; no edit; no purge/seal |
| Messages | Offset paging with one `GetMsg` per sequence; search scans the whole stream | Slow on big streams; paging is wrong when searching; no time/subject seek |
| Consumers | Read-only list on the stream page; resume (Phase 1) | No create/edit/delete, no consumer page, no peek |
| KV | Buckets CRUD; keys list; get/put/delete | No history, watch or conflict check; big buckets are slow |
| Object Store | Nothing | Everything |
| Lineage | Nothing | Mirrors, sources and republish are invisible |
| Dead letters (Phase 1) | Delete and republish messages | Reused here |

## Before starting
| Needs | Why | Status |
|---|---|---|
| Phase 1 stack merged (#38–#43) | Events, dead letters, trace and the acceptance suite are reused | open PRs |
| Phase 0 step 2: CI on pull requests | Phase 2 is mostly writes; every PR needs lint, unit tests and build in CI, not only lefthook | **not done**, do first |
| Production safety (Phase 0 roadmap) | Edits, purges and deletes need previews and typed confirmation | not built: steps 1–2 here build the part Phase 2 needs |

Phase 0 roadmap items still not built (new connection manager, several clusters with shareable `/c/:ctx` URLs, one WebSocket, OpenAPI + generated client, app shell) are **not** required: Phase 2 keeps the current `/dashboard/*` URLs, SSE and the hand-written `lib/api.ts`, like Phase 1 did. If one of them lands first, the step that touches it adopts it.

## How every step works
1. Branch from `develop` without tracking it: `git switch -c feat/... --no-track origin/develop`.
2. Change **one** thing. Leave anything else you notice for its own step.
3. Backend: test against a real NATS server (`natstest`; the 3-node cluster where replicas or leaders matter). Every write has a test that checks the server state afterwards, not only the response.
4. Frontend: component tests against MSW fixtures, then wire the real endpoint.
5. Run the checks:
   - Go: `go vet ./... && go test -race ./...`
   - Client: `cd client && pnpm lint && pnpm test && pnpm build`
6. Manual check in the running app: `make cluster-up`, then `make dev-full`.
7. Open PR → review → merge to `develop` → tick the step below.

**Every write** goes through the safety kit from step 1: a preview of exactly what changes, Copy as CLI, and typed confirmation for anything that loses data. Writes run only in the user's own account (the JetStream API can't write elsewhere); system-account users see other accounts read-only, from JSZ.

## Progress

| # | Step | Branch | Size | Status |
|---|---|---|---|---|
| 1 | Safety kit: preview, typed confirm, Copy as CLI | `feat/safety-kit` | S | ☐ |
| 2 | Read-only connections | `feat/read-only` | S | ☐ |
| 3 | Full stream config (nothing dropped) | `fix/stream-config` | M | ☐ |
| 4 | Stream workspace with tabs | `feat/stream-workspace` | S | ☐ |
| 5 | Edit a stream with a diff | `feat/stream-edit` | M | ☐ |
| 6 | Config as JSON/YAML, import and export | `feat/stream-config-text` | S | ☐ |
| 7 | Message browser: seek by sequence, time, subject | `feat/message-browser` | M | ☐ |
| 8 | Message view, permalinks, delete one message | `feat/message-view` | S | ☐ |
| 9 | Stream subjects: counts, top subjects, per-subject limits | `feat/stream-subjects` | M | ☐ |
| 10 | Purge and seal | `feat/stream-purge` | S | ☐ |
| 11 | Consumer workspace | `feat/consumer-workspace` | M | ☐ |
| 12 | Create, edit and delete consumers | `feat/consumer-edit` | M | ☐ |
| 13 | Consumer "what-if" preview | `feat/consumer-what-if` | M | ☐ |
| 14 | Safe peek at pending messages | `feat/consumer-peek` | M | ☐ |
| 15 | Pause/resume and priority groups (2.11+) | `feat/consumer-pause` | S | ☐ |
| 16 | KV keys at scale: filter, prefix tree | `feat/kv-keys` | M | ☐ |
| 17 | KV history and diff, restore a revision | `feat/kv-history` | S | ☐ |
| 18 | KV live watch and conflict-safe save | `feat/kv-watch` | M | ☐ |
| 19 | Object Store | `feat/object-store` | L | ☐ |
| 20 | Lineage graph: mirrors, sources, republish | `feat/lineage` | M | ☐ |
| 21 | Backup and restore a stream | `feat/stream-backup` | L | ☐ |
| 22 | Phase acceptance: full lifecycle + performance budgets | `test/phase-2-acceptance` | M | ☐ |

Order = safety first (every later step writes), then streams (most used), then consumers (depend on the stream page), then KV and Object Store (built on streams), then the cross-stream view, then the riskiest operation (restore), then the proof.

## Where the data comes from
| Data | How | Notes |
|---|---|---|
| Streams, consumers, KV, objects (read and write) | JetStream API, `$JS.API.*`, via `nats.go/jetstream` | Own account only |
| Other accounts' streams (read-only) | `JSZ` with `accounts=true&streams=true&consumer=true` (system account) | No writes; config detail only as far as JSZ gives it |
| Messages | Ordered consumer (seek by start sequence or time, server-side subject filter), `GetMsg` / direct get for single messages | No per-sequence loops for lists |
| Subject counts | `STREAM.INFO` with `subjects_filter` | Server caps the reply size; paginate with `offset` (verify) |
| Snapshot/restore | `$JS.API.STREAM.SNAPSHOT` / `RESTORE` chunked protocol | `nats.go` has no helper; implemented by hand (verify) |

---

## Step 1: Safety kit
**Commit:** `feat(client): previews, typed confirmation and Copy as CLI for writes`

**Problem.** Each write today has its own dialog (or none): delete stream is one click, the dead-letter and trace dialogs are hand-made. Phase 2 adds about twenty writes.

**Change:**
- `OperationPreview`: title, what changes (a list or a diff, see step 5), what can't be undone, and the equivalent `nats` CLI command with a copy button.
- `DangerConfirm`: for data loss (delete, purge, restore over, seal): the user types the resource name.
- `CopyAsCli`: one helper that builds `nats` CLI commands from an operation, so previews and findings use the same text.
- Move the existing dialogs (delete stream, delete bucket, dead letters, trace, probes, resume consumer) onto these.

**Tests:** typed confirm stays disabled until the exact name is typed; every migrated dialog shows its CLI text; snapshot of the preview layout in both themes.

---

## Step 2: Read-only connections
**Commit:** `feat(connection): read-only connections enforced on the server`

**Problem.** Nothing stops a click from purging production. A UI-only switch is easy to bypass.

**Change:**
- `read_only` on `/connect` and on saved connections (defaults to on when the saved connection is marked "production").
- Middleware: on a read-only session every non-GET under `/api/nats` except connect/disconnect returns `403 {"error": "Read-only connection"}`. Capabilities report `writes: {ok: false, reason}` so `Gate` dims write buttons with the reason.
- Header shows a "read-only" badge; a production connection gets a coloured band.

**Tests:** every write route returns 403 on a read-only session (table-driven over the router's routes, so new routes are covered automatically); reads still work.

---

## Step 3: Full stream config
**Commit:** `fix(streams): create and show streams with every setting`

**Problem.** `pkg.StreamConfig` has 16 fields; everything else (sources, mirror, republish, subject transform, placement, metadata, deny delete/purge, allow rollup, first sequence, consumer limits, per-message TTL, ...) is silently dropped on create and never shown.

**Change:**
- API takes and returns `jetstream.StreamConfig` as is (its JSON is the NATS wire format), so new server fields pass through without code changes.
- `GET /streams/:stream/config` returns the config exactly as the server stores it.
- Create form keeps the common fields; an "All settings" section shows the rest; unknown fields survive a round trip.
- Delete the old `StreamConfig` mapping code.

**Tests:** create with every field set (sources, republish, transform, metadata, TTL) → read back equal; a field the form doesn't know survives create.

---

## Step 4: Stream workspace with tabs
**Commit:** `feat(streams): stream page with Overview, Messages, Consumers, Subjects, Config and Activity tabs`

**Change:**
- `/dashboard/streams/:stream?tab=…`: Overview (state, limits usage with `UsageBar`, replicas and leader from Phase 1 JetStream health, health findings for this stream), Messages, Consumers, Subjects, Config, Activity (events from Phase 1 filtered to this stream).
- Tabs are links; refresh keeps the tab. Later steps fill Messages, Subjects and Config.

**Tests:** each tab has its own URL; Activity shows only this stream's events.

---

## Step 5: Edit a stream with a diff
**Commit:** `feat(streams): edit streams with a diff preview`

**Problem.** Streams can't be edited at all.

**Change:**
- `POST /streams/:stream/preview` with the new config → `{changes: [{field, from, to}], rejected: [{field, reason}], cli}`. Fields the server won't change (name, storage, retention in most cases, ...) are listed as rejected with the reason, before anything is sent (verify the list against nats-server).
- `PUT /streams/:stream` applies it; on a conflict (someone else changed it since the preview) returns 409 with the current config.
- UI: edit form → preview (diff) → confirm.

**Tests:** change subjects and max age → exactly two changes; change storage → rejected with reason; concurrent edit → 409.

---

## Step 6: Config as JSON/YAML, import and export
**Commit:** `feat(streams): edit and export stream config as JSON or YAML`

**Change:**
- Config tab: form ⇄ text editor (JSON or YAML), both editing the same object; invalid text keeps the form disabled with the parse error and line.
- Export a stream config (or all streams) as a file; "New stream from file".
- One small YAML library on the client only (the server keeps JSON). (Open question 2.)

**Tests:** form → YAML → form round trip is lossless; bad YAML shows the line; import creates a stream equal to the file.

---

## Step 7: Message browser
**Commit:** `perf(streams): seek messages by sequence, time and subject`

**Problem.** Listing calls `GetMsg` once per sequence; search reads the whole stream, and offset paging is wrong when searching.

**Change:**
- `GET /streams/:stream/messages?start_seq=|start_time=&subject=&limit=50` reads with a short-lived ordered consumer (`DeliverByStartSequence` / `ByStartTime`, server-side `FilterSubjects`), returns the page plus `next_seq`. No offsets.
- Text search only inside the fetched page window, labelled as such; no full-stream scans.
- UI: seek box (sequence, time, subject with autocomplete), newest/oldest, virtualised list, "load more".
- Remove `GetStreamMessagesWithSearch`.

**Tests:** 100k-message stream: first page < 200ms; seek by time lands on the right sequence; subject filter returns only matches; `next_seq` pages without gaps or repeats.

---

## Step 8: Message view, permalinks, delete one message
**Commit:** `feat(streams): message view with permalinks and delete`

**Change:**
- `/dashboard/streams/:stream?tab=messages&seq=123` opens that message: headers, payload as JSON / text / hex, size, time, copy.
- Delete one message (normal or secure erase), with preview; republish (reuses dead letters' republish).

**Tests:** permalink survives refresh; deleted message shows "no longer in stream"; secure delete calls the secure API.

---

## Step 9: Stream subjects
**Commit:** `feat(streams): subject counts, top subjects and per-subject limits`

**Problem.** Subject explosions and per-subject limits are invisible.

**Change:**
- `GET /streams/:stream/subjects?filter=&limit=` from `STREAM.INFO` with `subjects_filter`, capped (Phase 1 uses 10k); `truncated` when capped.
- Subjects tab: count of distinct subjects, top subjects by messages, tree by token (reuses Phase 1 subject tree), each linking to the message browser filtered to it.
- With `max_msgs_per_subject`: subjects at the limit highlighted.
- New diagnose rule `stream.subject_cardinality`: distinct subjects growing fast or above a threshold (with a rule test).

**Tests:** counts match published messages; cap sets `truncated`; the rule fires on a fixture.

---

## Step 10: Purge and seal
**Commit:** `feat(streams): purge (all, by subject, keep N, up to sequence) and seal`

**Change:**
- Purge options as the server offers them: everything, one subject, keep the newest N, everything below a sequence. The preview says how many messages go (from state and subject counts).
- Seal (one way: say so) and deny-delete/deny-purge shown on the Overview.
- All through `DangerConfirm`.

**Tests:** each purge mode leaves exactly the expected messages; sealed stream rejects writes and the UI hides write actions.

---

## Step 11: Consumer workspace
**Commit:** `feat(consumers): consumer page with lag, ack pending and health`

**Problem.** Consumers only exist as a list on the stream page.

**Change:**
- `/dashboard/streams/:stream/consumers/:consumer`: config, state (pending, ack pending vs max, redelivered, waiting pulls, last active), lag chart from Phase 1 metrics, open findings for this consumer, events, a link to the delivery wizard prefilled.
- Consumers tab on the stream page becomes a table linking here.

**Tests:** page renders push and pull consumers; findings filter to this consumer.

---

## Step 12: Create, edit and delete consumers
**Commit:** `feat(consumers): create, edit and delete consumers with previews`

**Change:**
- Form for the common settings (durable name, pull/push, filter subjects with autocomplete, deliver policy, ack policy and wait, max deliver, max ack pending, backoff) plus "All settings", same pass-through approach as step 3.
- Edit with a diff, rejecting fields the server won't change (verify); delete with typed confirm.

**Tests:** round trip of every field; editing a fixed field is rejected before sending; delete removes it.

---

## Step 13: Consumer "what-if" preview
**Commit:** `feat(consumers): preview what a consumer would receive before creating it`

**Problem.** Wrong filters or deliver policies are found only after the consumer has run.

**Change:**
- `POST /streams/:stream/consumers/preview` with a config → how many messages it would get now (from subject counts and the start position), the first 5 subjects/sequences it would deliver (read with an ordered consumer, nothing acked), and warnings: filter matches no stream subject, overlaps another consumer on a work-queue stream, starts at "new" on a stream with backlog.
- Shown live in the create/edit form.

**Tests:** filter matching nothing warns; deliver-by-time counts correctly; work-queue overlap warns; no consumer is left on the server.

---

## Step 14: Safe peek at pending messages
**Commit:** `feat(consumers): peek at pending messages without affecting delivery`

**Problem.** Looking at queued messages with a real fetch changes delivery and redelivery counts.

**Change:**
- `GET /streams/:stream/consumers/:consumer/peek?limit=20`: reads the stream from the consumer's ack floor + 1 with the consumer's filter, via `GetMsg`/ordered consumer only. Never touches the consumer.
- Splits the result into "delivered, waiting for ack" (between ack floor and delivered) and "not delivered yet".
- Labelled "read from the stream, not from the consumer".

**Tests:** after a peek, the consumer's delivered and redelivered counts are unchanged; split matches ack state.

---

## Step 15: Pause/resume and priority groups (2.11+)
**Commit:** `feat(consumers): pause until a time, resume, and priority groups`

**Change:**
- Pause until a time or for a duration; resume (generalises the Phase 1 resume). Gated on `consumers.pause`.
- Priority groups: show policy, groups and the pinned client; "unpin" action. New capability `consumers.priority` (verify the minimum version).

**Tests:** pause sets the deadline; resume clears it; unpin moves the pin; 2.10 shows both gated with the reason (acceptance matrix).

---

## Step 16: KV keys at scale
**Commit:** `perf(kv): filtered key listing and prefix tree for big buckets`

**Problem.** Big buckets are slow to list and hard to search.

**Change:**
- `GET /kv/buckets/:bucket/keys?filter=a.b.>&limit=&after=` with `ListKeysFiltered` (server-side wildcard), paged by key; total from the bucket state.
- Prefix tree by `.`-separated tokens, virtualised list, search box writing `?filter=` to the URL.

**Tests:** 100k keys: filtered page < 300ms; paging returns every key once.

---

## Step 17: KV history and diff
**Commit:** `feat(kv): key history, diff between revisions and restore`

**Change:**
- History of a key (`History`): revision, operation (put/delete/purge), time, size.
- Diff any two revisions (JSON-aware when both parse); "restore this revision" writes it as a new revision through `Update` (see step 18).

**Tests:** history after 3 puts and a delete; restore creates revision n+1 with the old value.

---

## Step 18: KV live watch and conflict-safe save
**Commit:** `feat(kv): live watch and saves that never overwrite someone else's change`

**Problem.** Two people editing the same key silently overwrite each other.

**Change:**
- Watch a key or filter over SSE (via `useEventSources`), changes flash in the list.
- Every save sends the revision it was based on (`Update`); a stale revision returns 409 with the current value, and the UI shows yours vs theirs with a choice.
- Create uses `Create` (fails if the key exists).

**Tests:** save with a stale revision → 409 and no write; watch delivers puts and deletes; the SSE connection closes on unmount.

---

## Step 19: Object Store
**Commit:** `feat(objects): object store buckets and files`

**Change:**
- `/dashboard/objects`: buckets (create with preview, delete with typed confirm, size/usage).
- `/dashboard/objects/:bucket`: files with size, modified, digest, metadata; upload (streamed to NATS, size cap from config), download (streamed), edit description/metadata, delete, links.
- Nav item and capability gate.

**Tests:** upload 10MB → download equal by digest; size cap rejected with 413; delete removes chunks.

---

## Step 20: Lineage graph
**Commit:** `feat(streams): lineage of mirrors, sources and republish`

**Problem.** Data flowing between streams (mirrors, sources, republish, subject transforms, cross-domain) is hard to follow.

**Change:**
- Builds a graph from all stream configs: edges for mirror, source (with filter/transform), republish; lag per edge from stream source info.
- Stream page Lineage tab (this stream's neighbours) and a global view; plain SVG with a fixed layered layout like the topology page, no graph library.

**Tests:** pure `BuildLineage` unit tests (mirror, source with transform, cycle, external domain); edge lag shown from source info.

---

## Step 21: Backup and restore a stream
**Commit:** `feat(streams): download a stream backup and restore it`

**Problem.** Backups need the CLI and file access on a server.

**Change:**
- Backup: `$JS.API.STREAM.SNAPSHOT` chunked protocol streamed to the browser as a download (config + data), with progress; no copy kept on the HeyNATS host.
- Restore: upload a backup → preview (name, size, config) → restore as a new stream or (typed confirm) over a deleted one.
- Hand-written against the JetStream API (no helper in `nats.go`); size cap; one at a time per session. (verify the protocol details against `nats` CLI / jsm.go.)

**Tests:** backup → delete → restore gives the same messages and config; cancel mid-download leaves nothing behind; oversize upload rejected.

---

## Step 22: Phase acceptance
**Commit:** `test: Phase 2 lifecycle and performance budgets`

**Change:**
- `internal/acceptance` (same build tag and version matrix as Phase 1): for stream, consumer, KV bucket and key, object store and object: create → read → edit with preview → delete, asserting server state each time; read-only connection gets 403 for each write.
- Performance budgets on a seeded cluster (1M-message stream, 100k-key bucket, 100 streams): first message page < 200ms, seek by time < 300ms, filtered key page < 300ms, streams list < 500ms. Measured server-side in the test, logged in CI.
- Playwright: stream create → edit (diff) → purge → delete; KV conflict flow.

**Done when:** all green on 2.10, 2.11 and 2.12 (2.11+ features gated on 2.10), budgets met; tick Phase 2 in ROADMAP.md.

---

## Open questions
1. **Phase 0 leftovers.** Step 2 (CI on PRs) is required before step 1 here. Should the bigger Phase 0 items (connection manager, `/c/:ctx` URLs, WebSocket, generated client, app shell) get their own plan before Phase 2, or stay deferred as in Phase 1?
2. **YAML.** Adds one client dependency for step 6. Alternative: JSON only in the editor, YAML only on export via a tiny serializer.
3. **Backup size and place.** Stream backups can be large. Proposal: browser download only, capped (default 1GB, configurable), no server-side storage. Larger ones: point to the CLI.
4. **Other accounts.** System-account users see other accounts' streams read-only (JSZ). Is that enough, or should HeyNATS offer "connect as that account" from a saved connection?
5. **Version checks marked (verify):** immutable stream/consumer fields (steps 5, 12), subject listing pagination (step 9), priority groups minimum version (step 15), snapshot protocol (step 21).
