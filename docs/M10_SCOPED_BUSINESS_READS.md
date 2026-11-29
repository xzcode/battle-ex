# M10 follow-up — scoped business queries and compact lobby

Baseline master 847376d2a75314bfe6b306771501da88e5bc4f91 passed the
platform business/replica-set, Windows native network and Windows installer
workflows. This follow-up keeps storage protocol 3 and the current
configuration fingerprint. It adds indexes, not new stored entity fields
or an offline data migration.

## Scope

In mongo-split mode the following 17 existing queries now use dedicated
read-only MongoDB snapshot transactions:

- Participant match detail (match, replay metadata and consent), public
  live match status.
- Own reports, own warnings, moderator report pages and suspension pages.
- Operator access, overview, delegated roles, audit, redacted sessions
  and redacted rooms.
- Team search/page, own team, team detail, tournament detail and tournament
  page.

Authentication, expiration and suspension checks use the existing indexed
session projection. Operator credentials are checked against immutable
configuration. Root identity and the delegated role rows read within the
same transaction determine permission; no mutable cached grants are used.
The same RBAC checks are shared by domain mutations and the new projections.
Role revocation on another committed authority is observed by subsequent
reads. A read overlapping a concurrent change may observe an older
consistent snapshot, not a partial transaction.

No query reconstructs the full domain, obtains its JVM-wide lock or writes
the global metadata fence. Lists are sorted deterministically; same-second
UUID ties for newly projected records use lexical canonical UUID order to
match MongoDB ordering in all modes. Team search preserves existing Java
case-insensitive substring/sort semantics and hydrates only the selected
page's rosters. Tournament pages hydrate entrants and slots for the selected
events only. Public live status reads active consent rows and fetches
eligible running matches in bounded ID batches. Reports and audit page
queries use explicit filters/sorts and new indexes. Operations session
pages join only the selected accounts' room/ticket rows and omit bearer
tokens, digests and private invitation codes. Counts and related rows
share one snapshot. No local fallback on MongoDB failure.

Memory and historical mongo modes keep their original domain reads and
mutation semantics. Expired account/session authorization is checked
independently of the scheduled cleanup; global room/queue counters may
reflect the last committed cleanup state. The existing worker must remain
enabled on at least one node as previously documented.

## Compact public lobby

Legacy GET /api/v1/lobby and legacy WebSocket authentication still return
the complete public rooms array. New clients opt in:

- GET /api/v1/lobby?compact=true
- First WebSocket auth frame: {"type":"authenticate","token":"<session>","compact":true}

The response adds compactRooms and publicRoomCount. In compact mode rooms
is an empty array; personal active room, competition view, member names
and authorization behavior are unchanged. The public room count is the
total visible count, independent of the current search. Only authenticated
clients can obtain room pages via:

```
GET /api/v1/rooms/public?game=cs16&search=literal&offset=0&limit=50
```

The result contains revision, offset, total and entries. Game is an exact
optional ID; search matches a literal case-insensitive substring of room
name or game ID (not a regular expression). Input length and page size
(1–200) are bounded; there is no room-count quota. A compound visibility/
game/ID index supports ordinary pages; arbitrary substring search still
scans matching index ranges. The returned summaries never contain private
rooms, network IDs, invitations or peer credentials.

The Vue client requests compact snapshots, uses server-side 50-row pages
and refreshes only when the room-list view is open. Changes are coalesced
with a periodic resync. Search/game changes reset the page, stale responses
are discarded, and deletion of the last room on a page moves to the nearest
valid page. A server that ignores compact opt-in and returns a legacy list
continues to use client-side filtering. Localized game labels remain in the
sidebar; compact text search is explicitly labeled as room-name/game-ID
search. Offset pages can shift when rooms are concurrently created/deleted.

## Remaining scale boundaries

This is a read-path isolation step, not complete horizontal write scaling.
Global fenced cross-entity mutations and scheduled domain decisions still
load active state. Public count queries, large team-header searches, large
event brackets and live consent collections have costs proportional to
their respective data. The old full-list compatibility path remains
available for old clients. Global revision notification fan-out, advanced
search indexes, cursor pagination and truly partitioned matchmaking,
room allocation and other cross-entity writes are future work. All data
continues using explicit BSON codecs without _class metadata.

## Acceptance

- Existing scoped business fixtures exercise two WebFlux JVMs on an
  isolated MongoDB replica set, including membership, team application
  privacy, tournament bracket and signed authorization revocation.
- A mixed read wave on an API-only node checks that the global metadata
  version, cache hits, full/delta loads, row commits and changed rows stay
  unchanged, while projectedReads increases. The first 68-query wave
  (concurrency 4) passed with p50 77 ms, p95 135 ms on the Tokyo host.
- The scoped moderation fixture passed replay metadata, consent,
  private warnings, cross-instance session/relay revocation and restart;
  55 persisted documents passed recursive no-class verification.
- Memory HTTP/WebSocket acceptance passed compact/legacy responses,
  private-room exclusion, search metacharacter literal matching, game
  filtering and page validation. Further final results are recorded below.

Run Maven package/tests, node scripts/test-platform.mjs,
bash scripts/test-mongo-split.sh community, bash scripts/test-mongo-split.sh
moderation, and the built Vue desktop browser acceptance. The existing
GitHub business matrix automatically includes these updated fixtures.

### Final local acceptance, 2026-11-29

- Eight Java tests, WebFlux executable JAR, Vue TypeScript and production
  build passed. The first compact-page build exposed a missing Comparator
  qualification; corrected and rebuilt successfully.
- Single-instance real HTTP/WebSocket and three-session built Vue browser
  regression passed, including room search/refresh, room creation/join,
  readiness, match lifecycle, teams, reports and review.
- Final two-JVM replica-set community fixture passed compact lobby HTTP/WS,
  cross-node room pagination, literal substring search, public/private
  isolation, RBAC/revocation, team and tournament consistency, and
  restart restoration. 76 mixed scoped queries (concurrency 4) had zero
  errors; p50 85 ms, p95 176 ms. The global metadata version and all
  full-domain restoration/cache and write counters on the API-only node
  remained unchanged. Recursive no-class check passed for 97 documents.
  These are small correctness/load-isolation fixtures on the development
  host, not a production throughput claim.
- Native Windows and full business CI for the exact submitted follow-up
  remain pending; no production service/database or actual game was used.

The later [schema-4 scoped activity upgrade](M10_SCOPED_ACTIVITY.md) supersedes the schema-3 deployment instructions and adds independent room admission and worker-mode queue ingress.
