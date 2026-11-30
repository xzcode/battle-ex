# M10 — scoped device key ownership and indexed ranked selection

## Schema 7: device key ownership

All split-mode device rows retain their original data object and gain
one derived top-level array, deviceKeys, containing the Ed25519 identity
public key and WireGuard public key in that order. One unique multikey
index covers both fields, including cross-type collisions. The sparse
index permits offline backfill of stopped prior versions; runtime
startup validates every device row's derived keys and rejects missing,
invalid or duplicate claims. The same codec emits these claims on
legacy general writes, so a general authority transaction does not
silently remove them. Scoped snapshot refresh changes only data fields
whose key material is unchanged.

Enrollment authenticates the session and suspension status, verifies
the same session-bound proof of identity possession as the legacy
implementation, and enforces the existing same-session replacement
policy. A key collision with another current session returns 403.
A revoked, replaced or expired session cannot keep a conflicting key
claim indefinitely; the transaction removes only the stale device
row after checking its session identity. The requesting session is
fenced by its exact digest and expiration. Concurrent login replacement,
logout and moderation conflict with that fence; concurrent device
claims conflict on the row or unique index and retry the snapshot.
No global metadata version or journal event is needed for enrollment.
A repeated enrollment using the same current-session keys refreshes
device liveness; disconnect retains the previous schema-6 behavior.
No new account, device, room or queue count limit is introduced.

The new scopedDeviceEnrollments metric is per-process, counts successful
enrollment requests including refresh, and is displayed in Operations.
Memory and original aggregate Mongo mode retain their original
enrollment path; no network-engine or cryptographic protocol changes.

## Explicit offline migration

Stop all older API and worker JVMs, drain transactions, pause relay
traffic, and take a consistent backup. Do not mix schema-6 and schema-7
writers. Keep the configuration fingerprint unchanged. Start one new
mongo-split instance with BATTLE_MONGO_MIGRATE_LEGACY=true. The
migration reads and validates the old committed state, backfills each
device's two public-key claims and advances the schema/fence in the
same transaction. The index is installed before backfill. Duplicate or
invalid stored claims fail the migration; never resolve them by silently
dropping accounts or overwriting keys. The unique index and migration
are intended for a controlled offline maintenance window, not a live
online schema rollout. A large device population requires measured
maintenance-window sizing and may need a separate bounded migration
procedure. No production migration is performed by the tests.

Schemas 2–6 can be upgraded explicitly; sealed schema-1 migration
creates schema 7 directly. The old sealed authority marker remains
schema 2. Disable the migration flag and start all remaining new nodes
only after successful validation. Old binaries reject the new protocol;
automatic downgrade is not supported.

## Ranked selector

The original domain chooses the first compatible pair in queue-time
then Java UUID order. Two ranked tickets must satisfy both players'
expanding Elo tolerance, increasing every 30 seconds. The later ticket
has the smaller or equal window. Group tickets by game/mode/region,
sort and coordinate-compress ratings, and sweep later tickets while a
range-minimum tree indexes the earliest prior ticket at each rating.
Each query finds the earliest compatible predecessor. Select the
lexicographically first pair, including across partitions. The
algorithm retains identical chronological and UUID tie-breaking,
default 1500 Elo and bilateral tolerance. Casual selection remains
chronological. Pathological imported long-overflow values use the
original reference scan to preserve legacy semantics.

The regular ranked pair search is O(n log n) time and O(n) memory
instead of O(n squared) comparisons. Repeated selections in the
existing 16-match worker batch still rebuild the index. Split-mode
ranked workers still load the eligible candidates and rating rows
from one partition; the new index is in memory, not an indexed MongoDB
ranked query. This round does not claim bounded ranked queue I/O,
physical sharding, production-scale latency, or certification of
arbitrarily large populations.

## Acceptance

- Maven JUnit tests include 300 deterministic randomized equivalence
  cases spanning games, modes, regions, timestamps and default ratings,
  plus a 20,000-ticket no-match case and a compatible final pair.
- The isolated two-JVM device fixture exercises authenticated concurrent
  ownership, cross-type collisions, proof rejection, replacement rules,
  stale claim reclamation, disconnect and restart.
- The schema-6 upgrade fixture builds the actual pinned 86b2b7e source
  and verifies key backfill before new enrollment, old-binary rejection,
  room, session, invitation, address and telemetry persistence.
- All split fixtures retain recursive no-class validation and now
  assert the unique index plus both derived key claims on stored rows.

Run:
\`\`\`sh
bash scripts/test-mongo-split.sh devices
BATTLE_V6_JAR=/path/to/pinned-schema6.jar bash scripts/test-mongo-split.sh upgrade-v6
bash scripts/test-mongo-split.sh relays
bash scripts/test-mongo-split.sh worker-ranked
\`\`\`

The test environment remains disposable and loopback-only. Real
commercial-game and production release gates are unchanged.

### Local acceptance — 2026-11-30

- The exact previous schema-6 commit 86b2b7e passed all three GitHub
  platform, Windows desktop and native network workflows.
- Java 21 Maven package and all 12 JUnit tests passed, including the
  randomized reference comparison and 20,000-ticket selector. Vue
  TypeScript and production build passed.
- Two-JVM device ownership fixture passed simultaneous duplicate claims,
  both cross-type collisions, proof and replacement checks, revocation,
  stale claim reuse and restart persistence, with no global metadata
  advancement on independent enrollments.
- The previous JAR was built from the identical Git tree of 86b2b7e;
  explicit offline schema-6 to schema-7 migration, key backfill before
  enrollment, old-binary rejection and persisted room/network state
  all passed.
- Scoped relay regression and ranked worker integration passed,
  including signed snapshot/lease validation, revocation, subnet
  reclamation, signed results, idempotent Elo and restart persistence.
- Recursive no-class and derived-key index checks passed for 26 device,
  20 migration, 44 relay and 32 ranked fixture documents. The initial
  new unit test had an extra Rating constructor parameter; it was
  corrected and the full Maven suite rerun. No acceptance was skipped.
  Exact-new-commit GitHub CI and production-scale validation remain open.
