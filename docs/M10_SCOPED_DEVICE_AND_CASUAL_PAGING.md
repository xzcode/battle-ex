# M10 — scoped device disconnect, network status and casual candidate paging

Superseded for deployment by [schema-7 device key ownership and ranked selection](M10_SCOPED_DEVICE_AND_RANKED_INDEX.md). The schema-6 behavior below is the historical baseline.

The exact schema-6 baseline a9a9fbd4a33de4df66acdd0a517730745ba94d3c passed
[platform business acceptance](https://github.com/xzcode/battle-ex/actions/runs/46331475246),
[Windows desktop/installer acceptance](https://github.com/xzcode/battle-ex/actions/runs/46331475226)
and [native Windows network acceptance](https://github.com/xzcode/battle-ex/actions/runs/46331475209).
These are previous-commit records, not real commercial-game certification.

## Network projections and device disconnect

In mongo-split mode, GET /network/info authenticates by the indexed
session/suspension projection. GET /network/relays reads the configured
relay status from committed live rows and the existing grouped unexpired
room reservation aggregation in the same read-only snapshot transaction.
Static, offline and draining states, ordering, capacity and public
response fields are unchanged. No mutable in-process relay state is used.

POST /network/disconnect authenticates in a snapshot transaction and
deletes a single enrolled device matching both account ID and the
current session digest. A repeated call is an authenticated no-op.
No global metadata version, full-domain reconstruction or journal write
is required. The existing snapshot and relay authorization checks
continue to deny disconnected devices; an overlapping transaction that
writes the same device conflicts. The operation does not log out the
account, leave the room, or release the room allocation prematurely.
Existing samples and reservations retain their normal lifecycle.

The existing general loader already refreshes network_devices on each
transaction, so scoped deletes remain visible to legacy general
operations. Memory and original aggregate Mongo mode keep their prior
domain behavior. Enrollment is intentionally still general: independent
enrollment requires preserving cross-account, cross-key uniqueness
between both Ed25519 and WireGuard key fields, with atomic claim
ownership under concurrent replacement.

Operations storage metrics add scopedDeviceDisconnects, counting
successful device-row deletions per process, not idempotent no-ops.

## Casual matching candidate pages

Worker mode in mongo-split now uses a keyset cursor on
(data.gameId, data.mode, data.region, data.queuedAt, _id) for casual
partitions. Each query returns at most 32 rows and the worker keeps
at most 32 eligible tickets (16 matches per transaction).
It checks the same session, suspension, room, match and tournament
invariants as before. Missing or unavailable accounts are skipped
rather than limiting the queue to the first page.

Equal-second tickets still use the domain's Java UUID comparison
(not MongoDB string ordering). Once enough eligible accounts have
been found, the remaining pages are restricted to the cutoff timestamp;
the best 32 are retained in original domain order. No permanent
candidate, room, account or queue-size limit is introduced.
Selection and assignment remain in one consistent MongoDB snapshot;
session fencing, ticket deletion and match/room insertion retain
their original atomic commit and retry semantics.

Ranked partitions still inspect the full candidate set to preserve
bilateral Elo eligibility. Very large stale queues or large equal-time
buckets can still require many pages in one snapshot transaction;
large-scale indexed ranked selection and production load validation
remain open. This optimization is not physical MongoDB sharding.

## Compatibility and acceptance

Schema remains 6. The new index is additive, and existing schema-6
records need no data rewrite. Older split schemas still require the
offline upgrade described in M10_SCOPED_NETWORK_WRITES.md. Keep all
production JVMs on an agreed version after normal rollout.

The existing replica-set relay and workers fixtures now additionally
check authentication, committed relay reservations, idempotent scoped
disconnect and revoked leases, and a casual queue spanning pages
with 34 real enqueued accounts at the same timestamp, spanning the
32-row query window and 16-match batch. Only their queuedAt values
are aligned in the disposable database to make the equal-second boundary
deterministic; no invalid account/session records are inserted.
The three-member replica-set failover fixture additionally checks
network projections and disconnect after primary election, and HTTP
503 for all three endpoints after majority loss.

Run:
\`\`\`sh
bash scripts/test-mongo-split.sh relays
bash scripts/test-mongo-split.sh workers
bash scripts/test-mongo-split.sh worker-ranked
bash scripts/test-mongo-failover.sh
\`\`\`

No production database is altered and no stable release, game
compatibility or production capacity is implied.

### Local acceptance — 2026-11-30

- Java 21 Maven package and all ten JUnit tests passed; Vue TypeScript
  checks and production build passed.
- The two-JVM relay fixture passed committed reservation/status reads,
  authentication denial, repeat disconnect, old-lease revocation, subnet
  reclamation and restart persistence. 64 authorization requests at
  concurrency eight measured p50 128 ms / p95 156 ms; 24 stable signed
  snapshots at concurrency four measured p50 110 ms / p95 137 ms.
  These small development-host measurements do not certify capacity.
- The independent workers fixture passed 34 real accounts in 17 casual
  matches across pages and equal-second UUID ordering, plus overlapping
  worker isolation, takeover, and 40 room-local readiness writes.
  Neither assignment nor readiness advanced the global commit version.
- The ranked worker regression passed signed results, concurrent
  idempotent Elo settlement, cancellation, restart persistence, and
  expired-session / pending-result cleanup.
- Recursive no-class checks passed for 48 relay, 166 worker and 32
  ranked fixture documents. The first local runner used a JDK 17
  executable and could not start a Java 21 JAR; the tests were rerun
  with Temurin 21. The first synthetic stale-ticket fixture was correctly
  rejected by startup integrity validation. It was replaced with a
  genuine account queue spanning 32-row pages, without relaxing
  validation. Full exact-commit CI is still required.
- The three-member disposable MongoDB replica-set fixture passed primary
  loss and election, acknowledged room-state retention, continued network
  projections/disconnect on the elected primary, and HTTP 503 for lobby,
  network info, relay status, disconnect and readiness after majority loss.
