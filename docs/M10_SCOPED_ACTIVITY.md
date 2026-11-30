# M10 — scoped room admission and worker queue ingress (storage schema 4)

Baseline e27ef7ef6076f7da863d1b54d9a9ebf991c0575b passed the full
13-job business/replica-set/Windows acceptance matrix. Schema 4 introduces
an admission write fence. All deployment nodes must use the same protocol.

## Transactions and invariants

In mongo-split mode normal manual room creation and joins read only the
authenticated session, active membership, ticket, relevant room/managed
match and tournament check-in rows. They use RoomDirectory's existing
validation for invitations, capacity, waiting state and readiness reset.
The write touches the actor's session document by incrementing the numeric
activityFence field and inserts/replaces the single room document. A unique
multikey index on room member IDs independently prevents a user appearing
in two rooms. The room revision check and transaction retry prevent a
last-seat race. The global metadata version is not incremented.

In worker matching mode, queue insertion/cancellation can similarly update
only the account's session fence and its ticket. The existing Competition
domain validates game, mode, region, pending result and current ticket.
The initial match assignment, inline queue mode and worker matching
decisions remain in the globally fenced authority transaction.

General authority writes use the same session document as a conflict
boundary for the union of old/new activity owners of changed room,
match, ticket and tournament check-in rows. Session replacement/deletion
already writes that document. Thus a scoped admission cannot slip between
the full-state transaction's membership/queue checks and its commit;
concurrent logout, suspension, matching and tournament assignment retry
against a fresh snapshot. Mongo transactions use snapshot reads, majority
writes and bounded transient retries. An unknown commit result retries
the commit, never blindly replays the business action. Missing/expired
authentication and suspension checks are retained. Scope operations with
existing tournament check-ins or expired pending result state fall back to
the existing cross-entity decision, so check-ins are cleared and pending
result expiry is handled as before. No unsafe fallback after a failed write.

Tickets join rooms and other independent active collections in the
general transaction's fresh-read set. The global journal/cache cannot
overwrite an independent ticket mutation. Match assignment still uses
globally committed match rows. The existing worker and expiration cleanup
must remain active on at least one authority node. Scoped requests do not
sweep unrelated sessions.

Session activityFence is internal numeric coordination metadata, not Java
type metadata or a public credential. Login creates a new session and can
reset the sequence. The lobby exposes activityVersion for that session;
the new desktop ignores an older sequence, in addition to its existing
global and per-room revision checks. Room and ticket change streams wake
affected lobby subscribers. Public-room list changes from other users
are also reflected by the bounded periodic resync. Operator telemetry
adds scopedAdmissions, scopedQueueWrites and activityFallbacks, all
local-process counters.

## Upgrade from schema 2 or 3

Stop ALL old authority and worker nodes and pause relay traffic. Take a
consistent MongoDB backup. Preserve the exact existing configuration
fingerprint. Start one upgraded JVM with BATTLE_STATE_MODE=mongo-split
and BATTLE_MONGO_MIGRATE_LEGACY=true. It checks the existing entity state,
adds the indexes (including unique active membership) and atomically
advances the schema and global fence. The original sealed schema-1 backup
marker remains schema 2. Schema-2 and schema-3 data are retained; no manual
row edits or _class mapping are needed. Then disable the migration flag
and start the other upgraded nodes. Existing old binaries reject schema 4.
No mixed-version writes or automatic downgrade are supported. Old in-flight
transactions must be drained before migration. New databases and explicit
legacy schema-1 migration initialize schema 4.

## Acceptance and limits

- Run the existing full business, Mongo replica-set and Windows workflows.
- New scoped activity fixture: bash scripts/test-mongo-split.sh activity.
- Previous-version upgrade fixtures: use pinned old JARs with
  BATTLE_V2_JAR=... bash scripts/test-mongo-split.sh upgrade and
  BATTLE_V3_JAR=... bash scripts/test-mongo-split.sh upgrade-v3.
- All fixture databases are disposable. The recursive no-class regression
  still inspects every collection and any sealed old payload.
- Initial real worker fixture passed with 112 HTTP requests, 8 extra
  accounts/rooms and 40 readiness writes, zero errors, p50 149 ms,
  p95 1422 ms across the mixed scenario; 57 persisted documents passed
  the no-class check. Not a production capacity measurement.

Remaining: independent matching assignment, scoped leave/start/finish for
managed matches, network allocation/lease renewal and subnet/relay capacity
transactions; global worker idle/cleanup scans; historical domain
reconstruction and full scans of active independent rows in general
decisions. There is no claim of fully independent partitioned writes or
production-scale throughput. Actual commercial-game acceptance, formal
signing and licensing remain separate gates.

### Local acceptance, 2026-11-29

- Java build and ten JUnit tests passed, including the two new activity
  fence owner-set tests. Vue TypeScript/production build, memory API and
  desktop browser regression passed.
- Two-JVM replica-set activity fixture passed: different-account room
  creation, same-account duplicate creation, simultaneous joins to two
  rooms, last seat, queue-vs-room race, queue cancellation and monotonic
  per-session activity sequence. Global metadata version stayed unchanged
  through the scoped wave (3,566 ms). General logout/login/departure and
  restart consistency passed. All 33 persisted documents passed the
  recursive no-class check.
- Community fixture passed the new check-in fallback and concurrent
  check-in/admission exclusion checks, plus team/event/RBAC and public
  room page regression. The 76-query read wave passed with no global
  fence movement or domain restores.
- The first activity fixture attempt timed out during account registration
  on the busy 2-vCPU development host; the corrected two-at-a-time account
  setup preserved all concurrent admission assertions and passed.
- The pinned previous schema-3 JAR built successfully, but the local
  migration fixture reached the remote execution time limit under
  concurrent host load. It is NOT marked passed. The CI matrix now runs
  separate pinned schema-2 and schema-3 upgrade jobs, plus the new scoped
  activity fixture. No actual deployment or live database migration.

### Subsequent CI and protocol 5

The previously pending schema-4 migration was verified by the successful [11-job schema-4 business CI run](https://github.com/xzcode/battle-ex/actions/runs/46221098942) and four jobs across both Windows workflows. The later [schema-5 independent worker upgrade](M10_SCOPED_MATCH_WORKERS.md) supersedes these deployment instructions.
