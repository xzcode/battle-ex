# M10 — scoped subnet allocation, relay reservations and renewal (schema 6)

The schema-5 baseline 5850464eb255ba7b93badec23a68ed7b98f74ce4 passed
the complete business, previous-version migration, Windows network and
desktop installation workflows. This follow-up removes the full-state
snapshot fallback for mongo-split network issuance.

## Scoped issuance

Memory and the original aggregate Mongo mode retain their domain path.
In mongo-split mode, one snapshot transaction authenticates the requesting
session, loads its enrolled device and current room, active devices,
existing allocation, relay generations/live rows and relevant probes.
Stable snapshots reuse the committed reservation and exact pair leases.
New or changed allocations use the same domain relay selection and room
address logic as the legacy implementation, with the committed database
view instead of mutable global maps. The existing 12-second snapshot
validity, nonce/session binding, signature and maximum lease are retained.
An offline/draining relay or missing authorization fails closed. The
HTTP API retains 204 for no room and 503 for unavailable relay capacity.

New subnets use deterministic room-hash starting blocks of 256 slots,
checking allocated slots and unexpired quarantine entries within each
block. Other blocks are probed if needed; no independent pool quota is
imposed. The unique allocation-subnet index arbitrates concurrent
collisions. The configured 4096–16384 slot range and existing IPv4
mapping are unchanged.

A new allocation, topology change or lease renewal increments the room's
internal networkFence and the chosen relay generation row's
reservationFence. The requesting device row is fenced as well.
The room membership/revision and relay generation are checked in the
transaction. The allocation and network revision, device refresh and
probe sample commit before the signed snapshot is returned. Competing
same-room issuance, room changes, selected-relay reservations, generation
takeover and device replacement conflict and retry. Unknown commit results
retry the commit. No global metadata version or global outbox update is
needed. The signature and IP remain stable on pure reuse.

Capacity-aware selection counts other unexpired reservations for existing
rooms, grouped by relay. All reservation increases for a selected relay
serialize on that relay's generation row. Moves away from another relay
can only reduce its reservation; a concurrent departure may conservatively
delay admission, not create capacity. Different relays do not contend on
one reservation lock. Heartbeats report observed load, not a promise of
external connection availability. A concurrent heartbeat or device
change can invalidate an overlapping snapshot; every relay authorization
still verifies the current membership, instance generation, exact lease
and enrolled device identities. No invalid grant becomes usable.

## Reclamation and integration

A worker-enabled authority checks abandoned allocations every five seconds,
in batches of up to 32. It retires the allocation and its network revision
in the same transaction that places the subnet into quarantine for at
least 840 seconds. Expired quarantine rows are removed. Room IDs/network
IDs are not reused. General legacy cleanup remains compatible with these
writes; general transactions refresh allocations, network revisions and
quarantine rows directly instead of trusting a stale global journal cache.
A worker must remain enabled for scheduled cleanup; device enrollment
continues to run the existing general prune.

Operator metrics add scopedAllocations, scopedRenewals and
reclaimedAllocations. These are local-process counts; snapshotFallbacks is
retained for response compatibility but no longer used for split issuance.

## Required offline upgrade

The split protocol is now schema 6. Older split binaries cannot start
after upgrade. Stop all API/worker JVMs, drain in-flight transactions,
pause relay traffic and take a consistent database backup. Preserve the
exact configuration fingerprint. Start one new authority with
BATTLE_STATE_MODE=mongo-split and BATTLE_MONGO_MIGRATE_LEGACY=true;
existing rows are validated, new indexes installed, and the metadata
schema/fence advanced atomically. Disable the flag and start all remaining
upgraded nodes only after successful validation. Schemas 2–5 are supported
as explicit offline sources; legacy schema-1 migration initializes schema
6. Do not mix versions or downgrade automatically.

## Acceptance and boundaries

Run the isolated replica-set fixtures:
```sh
bash scripts/test-mongo-split.sh relays
bash scripts/test-mongo-split.sh lease-renew
BATTLE_V5_JAR=/path/to/pinned-schema5.jar bash scripts/test-mongo-split.sh upgrade-v5
```
The relay fixture checks concurrent initial room allocations, capacity
exhaustion, exact signed pair leases, no global commit advancement,
instance takeover, revoked room membership and quarantine reclamation.
The short-lease fixture uses a real 30-second lease and refreshes
heartbeats/devices until renewal, checks stable IP and rejects the old
lease. The migration job builds the pinned actual old JAR separately.
All use disposable loopback-only MongoDB fixtures and the existing
recursive no-class check.

The grouped reservation lookup and reclamation scan still have a cost
proportional to the live allocation population. This is logical block
partitioning and per-node coordination, not physical MongoDB sharding.
Device enrollment/disconnect, general network status and broader domain
mutations still use global transactions. No multi-relay room sharding,
production capacity guarantee, game compatibility or actual deployment
is implied.

### Local acceptance, 2026-11-30

- JDK 21 Maven package and all ten JUnit tests passed. Vue TypeScript
  and production build passed.
- Real two-JVM MongoDB replica-set relay fixture passed concurrent
  room allocations, capacity refusal, instance fencing, generation
  renewal, room closure and transactional quarantine. Global metadata
  version remained unchanged during initial allocation, renewal and
  reclamation. 64 lease authorization requests at concurrency 8
  measured p50 133 ms and p95 156 ms; 24 stable signed snapshots at
  concurrency 4 measured p50 122 ms and p95 152 ms, all successful.
- Real 30-second lease renewal passed with unchanged IP, higher
  revision and expiry, rejection of the old lease, and unchanged global
  fence.
- The pinned actual schema-5 JAR built from
  5850464eb255ba7b93badec23a68ed7b98f74ce4. Explicit offline migration
  to schema 6 passed; old binary rejected, session/room/invitation/IP
  and telemetry preserved after restart.
- Split moderation regression passed, including cross-instance
  suspension and old-lease denial, restart persistence and audited
  revocation. Recursive no-class checks passed for 51 relay, 47
  short-lease, 22 upgrade and 53 moderation fixture documents.
- The initial network API generic-type compile failure was corrected.
  One fixture wrapper was edited during its execution and interrupted
  its final schema check; the complete relay and renewal fixtures were
  rerun successfully. These small development-host measurements are
  not production capacity tests. Exact-commit CI remains a release gate.
