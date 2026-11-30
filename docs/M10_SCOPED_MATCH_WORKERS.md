# M10 — independent partition matching (storage schema 5)

Baseline c46de1994dbacc0a891f9efa52be9ed2f1155732 passed all 15
GitHub business, replica-set, native network and installer jobs, including
the real schema-2 and schema-3 to schema-4 upgrade fixtures. This round
extends the schema-4 activity fencing contract to worker assignment.

## Runtime behavior

The new path is enabled when BATTLE_STATE_MODE=mongo-split and
BATTLE_MATCH_SCHEDULING=worker. The existing worker enable and partition
configuration remain unchanged. Inline scheduling, memory and legacy
mongo modes retain their previous behavior.

A worker processes game/mode/region keys independently. An explicitly
configured worker queries its own partitions. Wildcard workers discover
keys with two or more queued accounts by grouping the ticket collection,
not reconstructing the platform. Each tick can run up to four partition
transactions concurrently. Each transaction plans up to 16 matches;
these are processing budgets, not account, room or queue-size limits.
Further queued players remain eligible for later ticks.

Within each MongoDB snapshot transaction:

1. Read the selected partition's tickets and their current session rows,
   suspension status, active room/match membership, tournament check-ins,
   and, for ranked queues, pending results and per-game ratings.
2. Reuse the Competition domain's chronological pairing and expanding
   bilateral Elo tolerance. No cross-region, cross-game or cross-mode
   assignment. Construct the ordinary server-owned private two-player
   room and immutable match roster.
3. Increment the selected accounts' session activity fences with the
   exact committed session digests and expiry checks; remove their tickets;
   insert the room and match records atomically. All writes commit together
   under majority write concern. A logout, cancellation, login replacement,
   ban, tournament admission or competing worker that changes those accounts
   conflicts and retries from a fresh snapshot. The database's unique room
   member index is an additional guard. Unknown commit results retry the
   commit, not the business action.

No partition assignment updates authority_meta.version or appends a
global outbox event. Different partitions do not write a shared lock row.
Overlapping workers coordinate on the actual participants and may both
run; no process-local leadership is trusted. Scheduling is not a strict
global FIFO guarantee across concurrent partition snapshots.

Only active WAITING/RUNNING match rows can be created by these scoped
transactions. The general domain loader refreshes those active rows,
rooms and tickets in its own snapshot before start, finish, departure,
logout or other full-state decisions. Terminal and AWAITING_RESULT
transitions still use the general write fence and journal. Historical
rows use normal journal/cache catch-up; an independently assigned match
cannot disappear from an older cache. The existing session activity
sequence and room/ticket change streams notify the participants without
broadcasting an assignment to every lobby.

## Maintenance and operations

Worker-mode split authorities check for expired session rows and expired
pending results via indexed reads before starting a general cleanup
transaction. When neither is due, the idle tick does not reconstruct
the full domain. Suspensions are issued with session revocation in the
same committed general transaction; the worker also independently excludes
suspended accounts. At least one worker must remain enabled to handle
scheduled cleanup and the configured partitions.

Operator storage metrics add scopedMatchAssignments, maintenanceRuns
and maintenanceSkips. These are per-process counters and reset at restart.
No cluster-wide throughput claim is made from these values.

## Offline schema 5 upgrade

The persistence protocol advances from schema 4 to 5 because old writers
would not refresh independent active match rows. Do not run mixed versions.
Stop all old API and worker JVMs, drain in-flight transactions and pause
relay traffic. Back up the complete MongoDB database. Preserve its exact
configuration fingerprint. Start one new instance with
BATTLE_STATE_MODE=mongo-split and BATTLE_MONGO_MIGRATE_LEGACY=true.
The upgrade validates existing entity state, retains the existing rows
and atomically advances the metadata version/schema. The original sealed
legacy schema-1 migration marker stays at schema 2. Disable the migration
flag and start other upgraded nodes only after successful validation.
Schemas 2, 3 and 4 can be explicitly upgraded directly. New databases
and explicit schema-1 migrations initialize schema 5. No automatic
downgrade or live policy migration is supported.

## Acceptance

Run Maven tests and package, then the isolated replica-set fixtures:

```sh
bash scripts/test-mongo-split.sh workers
bash scripts/test-mongo-split.sh worker-ranked
BATTLE_V4_JAR=/path/to/pinned-schema4.jar bash scripts/test-mongo-split.sh upgrade-v4
```

The worker fixture checks partition isolation, takeover, scoped assignment
without global fence/outbox writes, exact room/match counts, historical
state after cancellation, independent readiness and bounded concurrent
traffic. The ranked worker fixture uses real ephemeral Ed25519 result
signatures and two worker authorities; it verifies assignment without
global fence writes, Elo idempotence, cancellation, and restart. The
maintenance test backdates only isolated fixture records with all test
JVMs stopped to simulate time passage; it does not change real production
timeouts or touch a production database. All fixtures retain the recursive
no-class check. CI builds the pinned actual schema-4 JAR in a separate
checkout for migration tests.

## Remaining scaling boundaries

Each scoped assignment reads the candidate set of one partition; wildcard
partition discovery scans queue keys, and ranked compatibility search
still has the existing pair-search cost. A very large individual queue
will require a more efficient paged/rating-indexed selector. Global domain
decisions still refresh active rows and reconstruct historical state.
Cross-entity match lifecycle writes, signed result settlement, network
subnet allocation/lease renewal and relay capacity reservation remain
globally coordinated. No independent subnet allocation, actual game
certification, high-load production guarantee, deployment or stable release
is claimed.

### Local acceptance, 2026-11-30

- Fixed the initial incomplete Java expression from the previous round.
  Maven build and all ten JUnit tests passed; Vue TypeScript and
  production build passed.
- Two-instance/overlapping-worker replica-set fixture passed independent
  game/mode/region assignment, no global version or journal change,
  exact room/match/ticket counts, cancellation history, worker takeover
  and room-local readiness. 115 actual HTTP requests across the mixed
  small fixture, zero errors, p50 123 ms, p95 628 ms; readiness waves
  took 168/156/153/145/171 ms. These are development measurements,
  not production throughput.
- Ranked two-worker fixture passed two signed-result settlements,
  idempotence, private room admission, cancellation, all-JVM restart,
  and additional pending-result / session expiry maintenance. The last
  expiry case shifts timestamps in the stopped disposable fixture only.
- Built the actual prior schema-4 source at c46de1994dbacc0a891f9efa52be9ed2f1155732.
  Real schema-4 to schema-5 upgrade required explicit opt-in, rejected
  the old binary afterward, and retained sessions, rooms, invitation,
  allocated IP and telemetry across restart.
- Recursive no-class checks passed for 54 worker, 32 ranked-worker and
  22 upgrade-fixture documents. Full exact-commit Windows and business
  CI remains a release gate. No production database was migrated.

The subsequent [schema-6 scoped network-write upgrade](M10_SCOPED_NETWORK_WRITES.md) supersedes schema-5 deployment instructions and removes the split network issuance fallback.
