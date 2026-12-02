# Windows LAN game compatibility and dual-peer acceptance

## Current acceptance boundary

The original Windows network CI passed one installed SCM service and one
real Windows Wintun adapter communicating with a simulated packet-queue
peer. It does not establish two native Windows game clients.

The Dual Windows native peer acceptance workflow runs two separate
windows-2025 jobs and one disposable Ubuntu coordinator per fixture mode. Each Windows
job installs the actual network service and verified official Wintun DLL.
Both join a private fixture room on the real Battle EX authority. Native
TCP/UDP sockets send and receive unique application payloads, five round
trips each in both directions, using the shared encrypted WSS relay. The
test checks the remote peer identity, local virtual IP, active relay,
peer withdrawal, and removal of the virtual IP on leave. It also probes
the allowlisted Warcraft III-style directed UDP broadcast and records
whether a real Windows UDP receiver observes it. Discovery is a separate
compatibility gate, not implied by a passing TCP/UDP fixture.

The coordinator uses only loopback services inside its Linux job and a
temporary Cloudflare Quick Tunnel for HTTPS/WSS. It creates two random
fixture accounts in memory, denies registration/login and relay-control
routes on the public proxy, and permits only necessary authenticated
fixture APIs and the authorized relay. Each peer uploads only an
ephemeral RSA public key to the same workflow run/attempt. The manifest
contains separate RSA-OAEP encrypted fixture credentials, not plaintext
tokens. Private keys never enter artifacts. A finite job timeout and
cleanup stop the tunnel, authority and relay. This is a development
fixture, not a production deployment, real NAT certification or a
general-purpose public relay. It does not depend on any user's server,
database, domain, GitHub PAT or repository secrets.

## Matrix

| Gate | Status |
| --- | --- |
| Two installed native Windows service/Wintun peers | Passed: run 46363908338 |
| Native TCP and UDP via forced WSS relay | Passed: run 46363908338 |
| Directed broadcast receive on two Windows peers | Passed in both directions: run 46363908338 |
| Actual two-Windows direct ICE/NAT | Passed: run 46382039700 |
| Warcraft III LAN discover/join/gameplay | Open; target official Legacy TFT 1.29.2 (build 9232), with licensed clients |
| Red Alert 1 native freeware multiplayer (G6A) | CnCNet original-engine direct spawner; native dual-Windows CI pending |
| Red Alert 2 LAN/IPX/edition compatibility | Open |
| CS 1.6 dedicated server / A2S query | Passed: official HLDS, 3 remote and 3 host-local rounds, run 46598990926 |
| CS 1.6 licensed Windows client join/gameplay | Open; legitimate client entitlement required |
| Open-source game's real LAN multiplayer | Passed: Teeworlds, run 46559200575 |
| Live game direct-to-relay failover / short soak | Passed: Teeworlds, 122.0s and 121.7s, runs 46562829604 and 46597010968; intermittent failure remains under investigation |
| Commercial game result/anti-cheat certification | Open |

No licensed commercial game clients are downloaded or distributed by
these tests. G4 obtains only Valve's anonymously distributed official
HLDS dedicated server on a disposable runner; game files are never
published as CI artifacts or included in Battle EX distributions. A successful network result is not a game compatibility
certificate. Quick Tunnel availability and latency are not production
performance metrics. Preserve the previous single-VM standard-user
pipe ACL acceptance; the dual-VM fixture uses the disposable runner's
existing account and does not claim a second standard-user ACL test.

## First dual-run evidence (2026-11-30)

[Run 46350652271](https://github.com/xzcode/battle-ex/actions/runs/46350652271):
both independent Windows jobs installed the SCM service and reported
a real Wintun overlay IP. Both immediately failed TCP listener binding
with WSAEADDRNOTAVAIL. IP enumeration does not establish Winsock readiness.
The next candidate waits a bounded interval for real TCP and UDP listener
binds on the assigned IP, preserves Windows address validation, and
prints dedicated adapter address-state diagnostics if binding still fails.
A peer reports failure to the coordinator so the run need not wait the
whole coordinator deadline. TCP/UDP transfer and actual game support
are still open until a subsequent real runner passes.

## Second dual-run infrastructure failure (2026-11-30)

[Run 46361692990](https://github.com/xzcode/battle-ex/actions/runs/46361692990)
built the coordinator and both native Windows agents. The temporary
cloudflared process exited before the HTTPS endpoint was published.
Neither Windows peer reached the native socket test. This does not
establish whether the first run's Winsock bind problem is resolved.

The next candidate makes three bounded tunnel startup attempts before
publishing the encrypted manifest. Each attempt must return this run's
identity over real external HTTPS, using a temporary health-only server
that closes before the restricted proxy starts. Failed tunnel processes
are terminated/reaped; the coordinator retains redacted startup
diagnostics. A same-run unavailable marker lets waiting peers fail
early when coordinator setup or manifest publication fails. The signed
relay origin is never switched after publication. The retry path is
covered by three Python tests (unreachable then healthy, wrong-run
health rejected and all attempts cleaned up, and real loopback health
server with denied application route). Actual Windows traffic,
broadcast reception and game compatibility still require runner evidence.

## Third dual-run evidence: G1 passed (2026-11-30)

[Run 46363908338](https://github.com/xzcode/battle-ex/actions/runs/46363908338)
on commit 97fda945d2e6dc9ea15cc4e94fcfab1bc97379ca completed all
three jobs successfully. The two Windows peers reported:

- [A](https://github.com/xzcode/battle-ex/actions/runs/46363908338/job/141665037748):
  SCM/Wintun, native TCP and UDP listeners bound in 1.517 seconds,
  five TCP/UDP round trips, directed broadcast reception, membership
  revocation and local virtual address removal.
- [B](https://github.com/xzcode/battle-ex/actions/runs/46363908338/job/141665037450):
  equivalent acceptance, listener bind in 3 milliseconds.
- [Coordinator](https://github.com/xzcode/battle-ex/actions/runs/46363908338/job/141665037680):
  the bounded tunnel retry recovered from a first startup failure;
  both independent peers recorded completion.

This proves bidirectional actual Windows TCP/UDP and directed-broadcast
traffic using the authorized forced WSS relay in the fixture. It does
not prove real game discovery or gameplay, two-Windows direct NAT
connectivity, every Windows network environment, or a stable release.

## G2: strict direct ICE and fallback fixture

The workflow retains forced relay (G1) and adds a separate ICE-enabled
matrix, with independent accounts, artifacts, coordinator, and two
Windows peers per mode. ICE uses Cloudflare's documented public STUN
endpoint (stun:stun.cloudflare.com:3478) solely for address discovery.
The existing relay protocol still handles authenticated room signaling
and fallback; there is no third-party TURN service or credential.
See https://developers.cloudflare.com/realtime/sfu/get-started/connection-patterns/ .

The ICE coordinator runs two loopback instances of the actual relay
binary: one for data, one for signaling. The restricted proxy exposes
only the matching routes; the G1 proxy still denies signaling.
After initial native TCP/UDP, both peers must observe ICE selection
before the coordinator terminates the **real WSS data relay process**.
Only successful TCP and UDP application round trips on both peers with
the relay disconnected, ICE selected, and increased direct byte
counters count as direct proof. Merely observing "ice-selected" or
successful fallback is insufficient. The new optional local agent ICE
diagnostic snapshot contains only candidate counts/types, states, and
traffic counters, not candidate addresses or signaling credentials.

Whether direct succeeds or not, the coordinator restores the data
relay (if paused), waits for both peers to observe it connected, then
stops the independent signaling backend. Both peers must observe
relay-fallback and repeat real TCP/UDP round trips before discovery,
withdrawal, and adapter cleanup. No signaling/data outage changes
production infrastructure. A same-run failure or absence of direct
proof never passes the strict G2 coordinator; completed fallback
evidence is retained in result.json. GitHub-hosted runner NAT and
network policies may prevent direct ICE even when the implementation
is sound. This is an actual environment-specific test, not a claim of
universal hole-punching reliability.

The six coordinator unit tests cover bounded tunnel bootstrap, actual
loopback health checks, the two-party outage/resume ordering, repeated
phase votes, rejection of a direct claim without a data outage, and
disagreement between direct results.

## G2 actual Windows direct/fallback evidence (2026-11-30)

[Run 46382039700](https://github.com/xzcode/battle-ex/actions/runs/46382039700),
commit 12f65bcd4903ef26a854356b30dc6775437c3cb5: all six jobs passed.
Both [ICE peer A](https://github.com/xzcode/battle-ex/actions/runs/46382039700/job/141723204512)
and [ICE peer B](https://github.com/xzcode/battle-ex/actions/runs/46382039700/job/141723204660)
selected ICE on the first attempt, observed server-reflexive candidates,
and completed 5/5 TCP and UDP application round trips after the data
relay process was stopped, with actual direct transmit and receive
counters increasing. Both completed fresh TCP and UDP round trips after
the coordinator restored data relay and terminated the separate ICE
signaling process; both reported directed broadcast reception, room
revocation and native virtual address removal.
The [ICE coordinator](https://github.com/xzcode/battle-ex/actions/runs/46382039700/job/141723204632)
confirmed each process transition and both strict gates. Forced relay
regression also passed. This verifies the particular GitHub Runner
network environment, not every residential NAT or long-duration match.

## G3: actual open-source game session (development fixture)

Selected game: [Teeworlds](https://github.com/teeworlds/teeworlds),
pinned upstream source commit 5d682733e482950f686663c129adc4b751c8d790
with pinned map and language submodules. Its own CMake HEADLESS_CLIENT
option builds the genuine native client without graphics and the
dedicated server. Code, map and other asset licenses remain upstream
(including the code's zlib-style license and the asset licenses);
the game is built on ephemeral Windows jobs and is not bundled in
Battle EX binaries, installers, releases, or uploaded as an artifact.

A separate game-mode coordinator uses a private custom-game room and
forced WSS relay, with no Warcraft-specific broadcast profile. Both
Windows peers must still pass the existing native TCP/UDP baseline.
Peer A runs the actual Teeworlds dedicated server on the authorized
overlay IP and dm1 map with public server registration disabled. Peer B
runs the unmodified headless client built from the same source and
connects directly to A's overlay IP. The real server must record the
remote overlay source entering the game and the real client must reach
STATE_ONLINE (which requires valid game snapshots). A uses only the
ephemeral game's loopback external console to check the player list and
send two distinct actual in-game chat messages; B must receive both
without leaving the game, with at least 15 seconds between messages
on the host. This proves a sustained actual game protocol session, not
just a connection or synthetic UDP echo. Both then leave the Battle EX
room and validate native address cleanup.

The G1/G2 broadcast checks remain independent. In game mode
discoveryReceived=false means not applicable, not failed Teeworlds
discovery; the game joins via an explicit virtual IP. No graphical
rendering, interactive player controls, two simultaneous playing clients,
commercial game compatibility, or real-game ICE performance is claimed.
The first Windows source build and game session must still run in CI
before this gate can be marked passed.

## G3 first run and Windows unicast route candidate (2026-12-01)

[Run 46478453628](https://github.com/xzcode/battle-ex/actions/runs/46478453628)
passed all six G1/G2 jobs. Both G3 Windows jobs built the pinned upstream
Teeworlds server/client and established their native adapters and bound
TCP/UDP listeners, but both timed out on TCP echo before starting the
game. Actual game join and synchronization are not yet verified.

The custom room used the original Windows /32 address plus peer host
routes, unlike the verified connected /24 discovery room. The exact
cause has not been proven by the first run. The new candidate pins
[Network Core EX ff72a492](https://github.com/xzcode/network-core-ex/commit/ff72a492b3b2947a59dac168916adfa7d13661a9)
from its isolated connected-room branch. Native Windows unicast rooms
now opt into a connected private /24 derived from the verified signed
snapshot. The core checks the full room prefix for route conflicts
before and during configuration, excludes the prefix from underlay
capture, and preserves exact peer /32 WireGuard and packet-guard
authorization. No discovery rules are enabled for a custom room.
Other platforms and existing explicit discovery profiles are unchanged.

The G3 test requires a connected /24 with no discovery codec and still
requires all five native TCP/UDP exchanges before running the real
game. On failure it records both transport outcomes, handshake/relay
counters and bounded dedicated-interface/peer-route diagnostics.
Upstream game processes do not inherit Battle EX or GitHub credentials;
game failure diagnostics are bounded and redact the fixture secrets.
Core policy/guard/discovery/protocol tests, Windows tunnel cross-compile,
Battle EX Go tests/vet, Windows agent and test cross-compile, and six
coordinator tests passed locally. Native G3 rerun is required before
claiming the route candidate fixes the observed problem. No commercial
game compatibility, production deployment or release is implied.

## G3 actual game session acceptance (2026-12-01)

[Run 46559200575](https://github.com/xzcode/battle-ex/actions/runs/46559200575),
commit c6471444d6622cdadeac092f6e9cfa27680bf651, completed all nine jobs
successfully, including the six G1/G2 regression jobs. Both G3 Windows
peers built the pinned unmodified upstream Teeworlds client and server,
used the connected custom-room /24 without discovery, bound their
native listeners, and completed five TCP/UDP round trips over forced WSS.
The actual dedicated server saw the overlay player enter and remain in
dm1, and the native headless client received valid game snapshots and
two real game chat messages. Both peers revoked membership and removed
the native virtual address on leave.

Evidence: [host A](https://github.com/xzcode/battle-ex/actions/runs/46559200575/job/142341980065),
[client B](https://github.com/xzcode/battle-ex/actions/runs/46559200575/job/142341979859),
[coordinator](https://github.com/xzcode/battle-ex/actions/runs/46559200575/job/142341979837).
The Windows connected-room candidate is now proven for this fixture;
the original /32 timeout alone did not conclusively establish its cause.

## G3 extension / initial G7: live game failover and timed continuity

A fourth independent fixture mode, game-ice, retains the original
forced-relay, ICE, and real-game regression modes. It uses the signed
custom-room /24 with no broadcast profile and the same pinned upstream
Teeworlds build. The game is started only once and must remain online:

1. Both peers complete the native TCP/UDP baseline, then the actual
   game joins and exchanges an initial unique message.
2. Both peers must select ICE. The coordinator stops the real WSS data
   relay while its independent signaling backend remains active. A
   fresh game message and increasing actual ICE transmit/receive
   counters on both peers are required before restoring the data relay.
3. The coordinator restores the WSS data relay and waits for both peers
   to report it connected before stopping ICE signaling. Both peers
   must observe relay-fallback, then exchange a fresh game message.
4. Four more distinct real game messages, separated by at least 30
   seconds each, must arrive in the same original session over WSS.
   The coordinator verifies each interval independently on its own
   monotonic clock (at least 120 seconds total after fallback).
5. The game server checks the authorized player list and exactly one
   entry event. The client log must stay in STATE_ONLINE after its
   original join; reconnecting cannot satisfy the gate. Room
   withdrawal and native address cleanup remain required.

The result includes direct/fallback proof, seven game messages per
peer, same-session continuity, and the coordinator-observed soak time.
The additional checks do not replace the proven G3 forced-relay
fixture. Nine coordinator unit tests, Go evidence/phase-order tests,
Go test/vet and Windows x64 test cross-compile passed before CI.
Real Windows evidence for this extension is still pending. This is
a short two-minute stability gate, not hours-long production soak,
zero-packet-loss certification, two interactive human players, or
commercial game certification. G4-G6 require legitimate game
installations and authorization; they are not replaced by Teeworlds.

## G7 short live-game continuity acceptance (2026-12-01)

[Run 46562829604](https://github.com/xzcode/battle-ex/actions/runs/46562829604),
commit 1eaa852bc9b72f85619ce7cf576e5f42956874c1, passed all twelve jobs.
Both native Teeworlds peers completed actual game traffic with WSS
data relay stopped and ICE counters increasing, then restored WSS and
stopped the independent ICE signaling process. The original game client
remained in STATE_ONLINE and received seven distinct game messages;
the host recorded exactly one player entry. Four fresh fallback
messages spanned 122.0 coordinator-observed seconds. Both peers
completed membership withdrawal and virtual address removal.
Evidence: [host](https://github.com/xzcode/battle-ex/actions/runs/46562829604/job/142354358437),
[client](https://github.com/xzcode/battle-ex/actions/runs/46562829604/job/142354358702),
[coordinator](https://github.com/xzcode/battle-ex/actions/runs/46562829604/job/142354358856).
This is the short stability gate, not a multi-hour soak or a claim
of zero packet loss or universal NAT compatibility.

## G4: official CS 1.6 HLDS server/query gate

The hlds mode creates a separate private cs16 room with authenticated
unicast peers, no game discovery profile and forced WSS. Host A obtains
Valve's [official Windows SteamCMD bootstrap](https://steamcdn-a.akamaihd.net/client/installer/steamcmd.zip)
using HTTPS and verifies the reviewed ZIP SHA-256. SteamCMD uses anonymous
login, app 90 with cstrike configured, and validates the installation.
Three bounded attempts accommodate incomplete app 90 downloads. CI checks
hlds.exe, cstrike/dlls/mp.dll and the de_dust2 map, recording their hashes
and the Steam app manifest build ID when present. It does not install
app 10, use an account, patch the server, bypass ownership, or publish
game binaries. The actual server content is fetched from Valve and may
change upstream; its hash/build evidence records what was tested.
See [SteamCMD](https://developer.valvesoftware.com/wiki/SteamCMD) and
[server query protocol](https://developer.valvesoftware.com/wiki/Server_queries).

The native Windows host launches the official dedicated server on the
signed overlay IP, UDP 27015, sv_lan 1, no master server registration.
Only the remote fixture peer is allowed in the scoped firewall rule;
the test checks the actual process owns the exact overlay UDP listener.
The remote Windows overlay peer must receive three valid A2S_INFO
and A2S_PLAYER responses, including challenge handling, run-specific
server identity, cstrike directory, de_dust2, Windows dedicated server
and an empty real player list. Host-local queries are recorded separately
after the remote phase, including their actual successful round count.
They cannot substitute for or block the independent remote query gate. The host must remain
alive until all query phases complete. Existing native TCP/UDP and
membership cleanup gates are unchanged. Local loopback parser tests
are not real HLDS execution. Native CI is required for the new gate.

G4 is split explicitly: dedicated-server launch and remote query
reachability are not a CS 1.6 gameplay/connection certificate.
A legitimate full Windows client is still required for real join,
movement, shooting, state synchronization and game continuity.
No commercial game client license has been obtained by this fixture.

## G4 first native attempt (2026-12-01)

[Run 46585858922](https://github.com/xzcode/battle-ex/actions/runs/46585858922)
on commit 3f6426815565ff9d29492f33e706105ad003b45c verified official
SteamCMD app 90/cstrike installation on the actual Windows host,
including build ID 15961496, HLDS executable, game DLL and de_dust2.
The first SteamCMD invocation reported complete required files but
exited 7; the bounded retry completed successfully. Both native peers
passed the existing connected-room TCP/UDP baseline. The host then
timed out querying its own HLDS UDP endpoint; redirected console output
was empty. No remote game query or client gameplay is certified.
The separate forced-relay Teeworlds mode did not run because all three
temporary HTTPS tunnel attempts failed; ICE/game-ICE, including live
game continuity, and forced-relay native network modes passed.
The existing native Windows network and desktop build workflows passed.

The next candidate uses the Windows CreateProcess API to start the
unmodified HLDS executable with a fresh console, no inherited standard
handles, explicit overlay address and port, and engine -condebug logs.
It writes a fixture-only server.cfg in the disposable installation,
so stock map configuration cannot overwrite the expected hostname or
LAN settings. Its firewall rule permits only the authorized room host's
local query and the authorized remote peer at the overlay UDP endpoint.
The host must first prove that its actual process owns exactly the
intended UDP listener, then pass real local A2S_INFO/A2S_PLAYER. It
checks the same listener again after all remote query rounds and
terminates the process before withdrawing the overlay. Bounded engine
log tails and separate listener/query failure states improve diagnosis.
The earlier timeout did not establish whether console initialization,
binding or local packet handling was the root cause. Native rerun is
required. No client download, ownership bypass, public exposure or
commercial gameplay claim.

## G4 second native attempt (2026-12-01)

[Run 46590187952](https://github.com/xzcode/battle-ex/actions/runs/46590187952),
commit 43b86d26975202c59de85aa92b612b430229a7d8, again installed the
official Windows HLDS package. Both Windows peers passed five real
TCP/UDP round trips in the signed cs16 overlay room. The fresh-console
launch proved that the actual HLDS process owned UDP 27015 on the
authorized overlay IP. Its engine log reported protocol 48, executable
version 1.1.2.7 (cstrike), build 10210 (Oct 7, 2024), the expected
server IP/port, and a missing optional map load config. The host-local
A2S_INFO request still timed out; the original barrier consequently
prevented the remote peer from ever sending the actual game query.

The third candidate first diagnoses ordinary same-address UDP delivery
on the game port using a temporary local echo socket; it closes that
socket before launching HLDS. The real server must own the exact
authorized listener, and the remote peer then sends three actual
A2S_INFO/A2S_PLAYER query rounds. The host verifies the original process
and exact listener before and after each round. Local A2S diagnostics
run separately afterward, recording zero to three complete responses
without inventing missing protocol/map/player-list evidence. The
coordinator requires three successful remote responses and a verified
host listener; local self-query status remains independently OPEN if
incomplete. This tests the intended cross-device game-server access
without treating a local query as a prerequisite. It is not a fix
claim for the underlying HLDS query timeout. A licensed client session
remains NOT RUN. No public listener or game ownership bypass.

Second-run forced-relay, ICE and regular Teeworlds modes passed all
nine jobs; the three game-ICE jobs did not run their game tests because
the temporary tunnel failed all three startup attempts. The three
HLDS jobs failed at the host-local query gate. The last verified
live-game continuity result remains run 46562829604.

The revised self-UDP diagnostic, query parser/challenge and gate tests,
11 Python coordinator tests, Go test/vet, and Windows x64 test
cross-compile passed on the isolated Seoul development host. The
third native CI run is needed to establish the remote HLDS result.

## G4 third native attempt (2026-12-01)

[Run 46591581839](https://github.com/xzcode/battle-ex/actions/runs/46591581839),
commit bb871111e0b96c7a7913b21b85b7a45730b88d2f, again installed and
launched stock HLDS. The host passed the exact same-address/UDP 27015
self-echo before engine startup and verified the real game listener.
Both signed peers passed the ordinary TCP/UDP baseline. The remote
peer actually sent the modern A2S_INFO request and received zero
datagrams, including no challenge response, before its bounded timeout.
The host log showed protocol 48, build 10210, the overlay binding and
the missing optional map load cfg, but did not prove map activation
or completion of the game engine initialization. The HLDS remote
query gate failed. The post-remote local diagnostic was not reached.

The fourth candidate keeps the genuine remote three-query gate and
adds a controlled comparison at precisely UDP 27015 between the two
authorized hosts, before the game server starts. It closes the
temporary UDP socket before starting the unmodified HLDS. An independent
loopback-only startup of that same engine is attempted and stopped
before overlay startup; its A2S result is diagnostic, not a substitute
for the remote result (GoldSrc can treat loopback specially). The
startup command buffer executes a unique post-map echo and status
diagnostic; a bounded engine-log read records whether the marker
actually appeared. Only the actual remote A2S responses count as
server query acceptance. The installer records presence and hashes
of official runtime libraries and copies only a missing Steam runtime
DLL from the same verified official SteamCMD installation, never
overwriting the downloaded engine or game DLL. The runtime dependency
hypothesis is unproven. No third-party server replacement, legacy
query weakening, public listener, or licensed client bypass.

The same run's forced-relay, ICE and ordinary Teeworlds modes passed
nine jobs. The game-ICE mode passed the live direct/relay transitions
but lost authenticated running state during the fallback soak, and the
host later could not find the player. It did not pass the 120-second
gate this time. The earlier successful run 46562829604 remains valid,
but repeatability is unresolved. The test now retains a bounded
redacted history of SCM state/peer-mode/revision and categorized
errors, so future failures distinguish authorization expiration from
engine or HTTP failures. No signed snapshot expiration, verification,
or fail-closed behavior was relaxed. Local tests and native Windows
cross-compilation do not establish the new CI outcomes.

## G4 fourth native attempt (2026-12-01)

[Run 46597010968](https://github.com/xzcode/battle-ex/actions/runs/46597010968),
commit 9e0a2bb1d07488c015da5f01ce6f43d78eecd1e9:
all twelve relay, ICE, game and game-ICE jobs passed. The live game
completed seven messages without reconnecting, including 121.7 seconds
of coordinator-observed WSS fallback. The three HLDS jobs failed.
All five recorded runtime libraries were already present in Valve's
server depot; no additional DLL was copied. Both the same-address
UDP 27015 echo and three cross-Windows echoes on the exact game port
passed. Stock HLDS bound its intended listener on loopback and overlay,
but neither returned an A2S datagram. The remote peer retained running,
authorized WSS state until the failure. The engine log ultimately
recorded a real Round_Start event: map/round activation was not absent.
The post-map diagnostic also logged "exec bex: not a .cfg or .rc file",
showing that the old hyphenated startup cfg argument was truncated.
The host's later authorization expiry occurred after its counterpart
failed and the coordinator terminated; that expiry is expected fail-
closed behavior, not the cause of the earlier remote A2S timeout.

The fifth candidate removes -nomaster from the stock HLDS startup
arguments while preserving sv_lan 1 before map activation and in
server.cfg, exact signed overlay binding, the private room, and the
scoped firewall rule. It does not enable an Internet game server.
Reference: https://github.com/rehlds/ReHLDS/issues/688 reports that
the master-disable switch can also suppress server information queries.
This is comparative evidence, not proof of the behavior of this exact
Valve binary. The documented LAN-only setting remains:
https://help.steampowered.com/en/faqs/view/58CB-73CB-1709-6182 .
The actual game engine and installed depot are unchanged. Alphanumeric
fixture hostnames and a simple bexpostmap.cfg filename avoid the
observed command-line parsing problem, and the console diagnostic
queries sv_lan and status. Three real remote INFO/PLAYER exchanges
and the independent local diagnostics remain required or explicitly
reported OPEN, as before. No official client gameplay is claimed.

A terminal peer failure now makes all subsequent authenticated barriers
return failed=true and rejects late success reports. The coordinator
retains the fixture for at most 18 seconds so the other peer can
receive the failure and terminate instead of waiting for its entire
120-second barrier deadline. This bounded failure drain does not relax
signed authorization or convert failure to success. Twelve coordinator
unit tests (including an actual loopback HTTP failure exchange), Go
test/vet, LAN startup argument checks and Windows x64 test compilation
passed locally. The new native result remains pending.

## G4 fifth native attempt: dedicated-server acceptance passed (2026-12-01)

[Run 46598990926](https://github.com/xzcode/battle-ex/actions/runs/46598990926),
commit e96b6a61392dd1a0b4a007e18c712db3ab031fee, passed all three HLDS
jobs. Valve SteamCMD anonymously installed app 90/cstrike, build
15961496, and all recorded runtime DLLs came from the server depot.
The actual native Windows server owned exactly the signed overlay
listener on UDP 27015, and the post-map console marker was observed.
Both peers passed the same-port UDP baseline. The independent Windows
peer then received three complete A2S_INFO/A2S_PLAYER responses from
the real stock HLDS server, protocol 48, Source response format,
de_dust2, cstrike. The host received three complete self-query
responses on its overlay IP. Both peers withdrew room membership
and removed their virtual IPs. The separate 127.0.0.1 HLDS query
diagnostic remained OPEN (exact listener, post-map marker observed,
no response); this is not the same as the passing overlay self-query.

Evidence: [host](https://github.com/xzcode/battle-ex/actions/runs/46598990926/job/142475135373),
[remote peer](https://github.com/xzcode/battle-ex/actions/runs/46598990926/job/142475135589),
[coordinator](https://github.com/xzcode/battle-ex/actions/runs/46598990926/job/142475135359).
Removing -nomaster and correcting GoldSrc's command-line parsing
together resolved the observed overlay A2S failure in this run.
The two changes were not independently A/B tested, so the exact
causality of each is not established. The native binaries and signed
room network implementation were not replaced. This proves actual
CS 1.6 dedicated-server startup and server-browser query access over
forced WSS, not the licensed client joining, gameplay synchronization,
LAN broadcast discovery, anti-cheat, or P2P game continuity.

## G5 and G6: licensed client acceptance prerequisites

G5 targets the publisher-supported Warcraft III Legacy TFT 1.29
client, with the official 1.29.2 build 9232 as an explicitly
documented starting candidate. Blizzard made Legacy available to
Warcraft III owners on April 29, 2026, and documented the 1.29.2
update on May 8, 2026:
https://us.forums.blizzard.com/en/warcraft3/t/warcraft-iii-legacy-the-frozen-throne-129-now-available/38037 .
Blizzard's September 12, 2026 Reforged 3.0.0 notes say that LAN was
removed from Reforged in favor of the classic client:
https://us.forums.blizzard.com/en/warcraft3/t/warcraft-iii-reforged-forsaken-kingdom-patch-notes/38400/1 .
Therefore current Reforged is not the LAN acceptance target.

Use two independently authorized Windows installations obtained through
the publisher's Battle.net app. Record actual executable version and
SHA-256, map identity, room profile and network path. Start a real
Legacy LAN lobby on host A; verify that B sees the intended game in
the real LAN browser, joins, loads the same map, and exchanges real
player commands in a match. Observe native game state for at least
two minutes; confirm a direct-path run and a forced-relay run
separately. Record unexpected disconnects and leave/route cleanup.
Only perform an in-game failover trial once both base paths pass.
Existing Warcraft-style UDP discovery evidence is a prerequisite,
not a substitute for these observations.

G6 must identify Red Alert 2 and Yuri's Revenge separately. Use
legitimately acquired matching editions on both Windows machines.
Record original game version and actual supported network transport,
rather than assume the original IPX-based LAN and modern IP
adaptations are interchangeable. Do not introduce unofficial
executable replacements or claim L2/IPX compatibility from L3 UDP
tests. A real lobby, join, matching map, synchronized player commands,
stable match and room cleanup are required before certification.

Neither licensed client installation is currently available to the
ephemeral runner fixture. Do not store publisher credentials,
product keys or proprietary game files in this repository or public
CI artifacts. G5/G6 remain OPEN. A free engine or single-player demo
does not establish retail game multiplayer compatibility.

## G6A: Red Alert 1 original-engine freeware multiplayer (2026-12-01)

Red Alert 1 was released as freeware in 2008. The first Red Alert-series
fixture uses the free multiplayer package published on
https://cncnet.org/red-alert (Funky\'s client / Multiplayer + Skirmish).
It does not use a Red Alert 2 download, an OpenRA recreation, or a
modified Battle EX copy of the game. The package was downloaded and
extracted on the isolated development host; its full package hash,
original RA95 spawner binary, compatibility renderer, game data and
Middle Mayhem (2) map were verified. Only a noncommercial, private
development fixture is intended; no CnCNet public chat, lobby, ladder,
tunnel or updater is used. CnCNet terms prohibit commercial use of its
software; this test does not license it for inclusion in a commercial
product. See https://cncnet.org/terms-and-conditions .
The upstream published spawner source was reviewed at
https://github.com/CnCNet/ra-patches/tree/0473671144b0927f8c9d19fd948f18c4d10fb97f .
The downloaded community package is not claimed to have been built
from that exact archived source commit.

A separate three-job Windows RA1 workflow obtains the same SHA-256-
pinned official community package and pinned innoextract tool on
each ephemeral Windows VM. It extracts data without running the
installer, verifies the actual game executable/assets and map, and
runs two native ra95-spawn.exe processes. The private custom room uses
the existing signed connected /24 and forced WSS relay, no public game
service or third-party tunnel. Spawn settings declare two reciprocal
human players, same game ID/seed/map, no AI, direct UDP 1234 with
Tunnel.Port=0. The test uses the game's existing cnc-ddraw wrapper
with windowed GDI, not a synthetic game implementation. Per-program
firewall rules block all non-peer IPv4 and IPv6 destinations/sources
and permit only the authorized incoming overlay peer at the game port.

After the native TCP/UDP baseline, synthetic echo listeners are closed.
Each actual game PID must own UDP 1234, and its own ratest.rarec
event recording and the authorized bidirectional WireGuard counters
must advance. Both independent peers must pass three additional
20-second progress windows; the coordinator checks the time separately.
No stale replay, game-end/desync evidence, game process exit or
lost running peer status is allowed during the match. The replay
growth requirement is based on the original engine\'s frame event
recording (EA published CODE/QUEUE.CPP, Queue_Record), not a header
file or simulated packet proof. This is an initial automatic two-human-
slot match-progress gate, not a claim of manual player commands,
native LAN-browser discovery, match-end/resign handling, the unpatched
IPX game, Red Alert 2, anti-cheat, or all NAT environments.

Only hashes, aggregate byte counts, elapsed time and outcome JSON
are retained as evidence. No executable, game asset, map, full
replay or spawn config is published as a CI artifact. The dedicated
runner installation directory is deleted in an always-run cleanup
step, and the isolated development download/extraction is also
removed after verification. The first native RA1 result is pending.

## G6A first native attempt (2026-12-01)

[Run 46644433647](https://github.com/xzcode/battle-ex/actions/runs/46644433647)
on commit 9d66ac3e05e450527a76d3861bb6c5fe97396566: both Windows
runners obtained the reviewed package and extractor, then failed at the
spawn.xdp component checksum. No game process or native match was run;
the coordinator correctly aborted on a failed setup artifact.
A fresh independent extraction of the identical SHA-256-pinned
installer using the pinned Linux innoextract 1.9 binary confirmed
a transcription error in the expected spawn.xdp SHA-256 (fc6eb9
instead of fc6bb9). This was not evidence of different Windows game
data or a Battle EX network failure. The platform-independent
verify_game_components routine was exercised against all seven actual
extracted components; all matched after correction. The second
native run retains every package/component checksum and now reports
expected and actual hashes on mismatch. No game binary or asset was
modified, repackaged, or committed.

## G6A second native attempt (2026-12-01)

[Run 46673108002](https://github.com/xzcode/battle-ex/actions/runs/46673108002),
commit 7e5901a48fce7c52be9a25afc32ff009046112a1, passed the pinned
freeware package, extractor and all seven game-component hash checks on
both Windows runners. Both signed private-room peers installed the
actual SCM/Wintun network service, verified the connected /24, bound
their authorized addresses and passed five native TCP and UDP round
trips through forced WSS. The game-specific New-NetFirewallRule
operation then returned HRESULT 0x80070057 (invalid address prefixes)
on both machines, before any RA1 executable was launched. The
subsequent cleanup also reported an error when no rules existed.
The coordinator correctly recorded both failures. Both runner game
installation cleanup steps completed; no real RA1 match is certified.

The third candidate keeps the same pinned original-engine package,
private room, UDP port, actual recording-progress and timed traffic
gates. It replaces the rejected mixed IPv4/IPv6 CIDR complement
(including ::/0) with two explicit IPv4 intervals on either side of
the authorized private peer and one separate IPv6 interval. Unspecified
addresses are not usable remote endpoints. The exact rejected prefix
was not isolated in the earlier run. Microsoft documents address
ranges as valid inputs:
https://learn.microsoft.com/en-us/powershell/module/netsecurity/new-netfirewallrule?view=windowsserver2025-ps .
Each program-specific block rule is created and verified individually
in the effective ActiveStore. The fixture additionally requires
enabled firewall profiles and scoped inbound/outbound UDP allow rules
for the signed peer, local overlay address, battle0 interface, and
port 1234. Its readback checks effective rule direction, action,
enabled state, executable and remote address interval, accepting
equivalent Windows canonical subnet/address notation. No system-wide
firewall disabling or public network permission is added. Partial
setup cleanup removes only the fixture's own named rule group and
is safe if no rule was created. The launch remains gated on successful
firewall preflight. Actual Windows acceptance of the new intervals
requires the third native run.

Local Go Test/Go Vet, address-boundary and filter-equivalence tests,
13 coordinator tests, and Windows x64 test compilation passed.

## G6A third native attempt

[Run 46675716015](https://github.com/xzcode/battle-ex/actions/runs/46675716015),
commit 944cb24c10efd4f35dfda6056f70f52c380ba5d5: both Windows peers
passed the package/component hash checks, actual SCM/Wintun adapter,
and five real TCP/UDP round trips through forced WSS. The two IPv4
complement intervals were created and read back successfully on both
machines. NetSecurity rejected the subsequent IPv6 interval with
"An unspecified, multicast, broadcast, or loopback IPv6 address was
specified" (HRESULT 0x80070057). Neither game executable launched.
Both fixture cleanup steps completed. Native RA1 match remains OPEN.

The fourth candidate retains the accepted IPv4 intervals and their
effective ActiveStore readback. Instead of trying additional literal
IPv6 ranges, it creates two deny-only Windows Filtering Platform ALE
rules at AUTH_CONNECT_V6 and AUTH_RECV_ACCEPT_V6. Each matches only
the exact reviewed game executable's application ID. No permit filter,
system-wide block, firewall disabling, or global IPv6 configuration
change is used. The WFP session is dynamic, with the fixture's own
unique sublayer and filter IDs, and stays alive until the game process
has stopped. On error/exit it is closed, with automatic removal on
owning-process termination. This uses the BSD-3-Clause
github.com/tailscale/wf library pinned at
v0.0.0-20240214030419-6fbb0a674ee6, solely in Windows test code.
See https://pkg.go.dev/github.com/tailscale/wf for the API and license.
The production Windows agent dependency closure does not include wf.
No production network dependency versions were changed. The WFP API
acceptance is required before starting the actual game; native
filter installation and game execution remain unverified until CI.
Local Go test/vet, Windows x64 test compilation and Windows vet, and
13 coordinator tests passed. All original game progress and cleanup
gates remain unchanged.

## G6A fourth native attempt, retry and fifth candidate

The first attempt of
[run 46679039701](https://github.com/xzcode/battle-ex/actions/runs/46679039701)
was blocked by three bounded temporary HTTPS tunnel startup failures.
Attempt 2 reached the actual native network and game-firewall preflight:
both Windows runners verified all game components, native SCM/Wintun,
five TCP/UDP round trips, and all six scoped IPv4 firewall rules.
Runner A successfully installed its IPv6 filters; runner B failed
inside the test-only github.com/tailscale/wf library with Go 1.26.11
runtime fatal error "bulkBarrierPreWrite: unaligned arguments" in
toFilter0/AddRule. A subsequently timed out at the ra1-ready barrier.
No original RA1 engine was launched. Both temporary installations were
removed by the existing cleanup step. Native match acceptance remains
OPEN; the failure does not establish a game-engine or overlay defect.

The fifth candidate removes the wf module and its extra dependencies,
restoring the pre-WFP Go manifests. The test directly calls the
documented native Windows WFP user-mode API in fwpuclnt.dll using
aligned x64 ABI objects, with the 16-byte FWPM_FILTER0 context union
and compile-time size/offset checks. It obtains the exact game
application ID with FwpmGetAppIdFromFileName0, opens a dynamic
session, creates the fixture sublayer, installs two app-scoped
IPv6 ALE deny-only rules, and reads both back by key, validating
layer, sublayer, block action, flags, condition and application
blob. No new permit filters or machine-wide configuration are
introduced. The existing proven IPv4 policy is unchanged.

Before publishing the peer key, each RA1 runner must now complete
four actual native filter creation/readback/close cycles with GC
between cycles, and independently confirm that closing the dynamic
session removed each filter. This preflight does not require a
temporary public tunnel. Failures publish the same unavailable
setup marker, rather than allowing the coordinator to assume the
peer is ready. The RA1 outer Python runner reports terminal native
test failure to the authenticated coordinator even if a Go runtime
crash bypasses its deferred cleanup. An always-run step also stops
only the exact disposable game executable, checks and removes only
its own named IPv4 firewall group, and deletes the temporary game
installation. The full native match still requires both actual
game processes and the unchanged 60-second recording/traffic
acceptance. Local Go tests/vet, Windows x64 compilation including
ABI assertions, Windows vet, Python compilation and 13 coordinator
tests passed. The native WFP cycles and game execution still need
the fifth CI run.

API references:
https://learn.microsoft.com/windows/win32/api/fwpmtypes/ns-fwpmtypes-fwpm_filter0
https://learn.microsoft.com/windows/win32/api/fwpmtypes/ns-fwpmtypes-fwpm_session0
https://learn.microsoft.com/windows/win32/api/fwpmu/nf-fwpmu-fwpmengineopen0
https://learn.microsoft.com/windows/win32/api/fwpmu/nf-fwpmu-fwpmfiltergetbykey0

## G6A fifth native attempt and downloader resilience follow-up

[Run 46686127528](https://github.com/xzcode/battle-ex/actions/runs/46686127528)
on commit 81439f7283c1988836089dba3f1ba4e3d62e0883: both Windows
runners independently passed the native x64 WFP ABI check and four
real create/readback/close cycles. All eight cycles confirmed that
closing the dynamic WFP session removed its filters. The previous
third-party library runtime crash did not recur. Both extracted game
packages passed integrity verification and the final cleanup steps.
The first attempt was blocked before match execution by three
temporary HTTPS tunnel startup failures. The second attempt's
runner A could not fetch the pinned innoextract GitHub release asset:
the redirected download returned HTTP 618 (jwt:expired). Runner B
passed native preflight again. The coordinator correctly stopped
on unavailable peer setup. No RA1 game process was launched.

The separate [full native regression run 46686127213](https://github.com/xzcode/battle-ex/actions/runs/46686127213)
completed all 15 jobs successfully (relay, ICE, Teeworlds,
Teeworlds live-path transition and official HLDS). This does not
establish a Red Alert 1 match result.

The follow-up changes only the RA1 installer and its dedicated CI
workflow. Downloads have at most four attempts with bounded
backoff. GitHub release downloads restart at the pinned public
release URL with a fresh cache-busting query, rather than retrying
an expired signed redirect. No-cache headers request a fresh
response. Non-transient errors fail immediately. Every download
still has the original size and SHA-256 limits; wrong or oversized
bytes are rejected immediately without retry or writing a file.
The downloader does not log temporary signed URLs. Five offline
unit tests cover expiry recovery, retry limits, integrity failures,
nonretryable errors and unchanged CnCNet origin. The revised
downloader also successfully fetched and verified the actual
pinned innoextract archive on the isolated development server;
the temporary archive was removed. All 13 coordinator tests passed.
Native WFP preflight acceptance is now verified. A dual-engine
RA1 match remains OPEN pending a successful fixture run.

## G6A sixth native attempt and seventh candidate (2026-12-02)

[Run 46688210747](https://github.com/xzcode/battle-ex/actions/runs/46688210747) on the preceding master commit passed the pinned download, extraction, native WFP preflight, private connected /24 and five native TCP/UDP round trips on both runners. Both game processes were launched after the scoped firewall checks, but each timed out waiting for the actual process to own the intended UDP 1234 listener. No synchronized match passed. This does not establish the cause of the game startup failure.

The seventh candidate retains the hash-pinned freeware distribution, scoped firewall policy, exact native listener gate and timed replay/traffic requirements. An independent extraction of the pinned package confirmed the shipped ddraw.ini defaults (including handlemouse=true and noactivateapp=false). Instead of replacing the entire file, only the three global rendering options are adjusted for windowed GDI, preserving the distribution's other settings. The stock freeware configuration already provides its own CD mode; the startup now passes only the upstream -SPAWN argument. These are candidate changes, not a proven root-cause fix. A bounded read-only failure snapshot records the actual process's window category, responsiveness, session IDs, interactivity, DirectDraw module observation and PID-scoped TCP/UDP local ports/address classes, without logging window text, remote IPs or game assets. The local RA1 Go tests passed; actual Windows acceptance still requires the next CI run.

## G6A seventh native attempt and eighth diagnostic candidate (2026-12-02)

[Run 46799460199](https://github.com/xzcode/battle-ex/actions/runs/46799460199) reached the actual RA1 process launch on both Windows runners after the native TCP/UDP and scoped firewall checks. Both timed out at the game-owned UDP 1234 listener gate. Each failure snapshot reported an interactive, responding Red Alert window in the runner session with no TCP or UDP endpoints. Cleanup completed on both peers. There is no certified synchronized match.

Static inspection of the same hash-pinned freeware package verified that the original engine is PE32, imports DDRAW.dll and WSOCK32.dll, and contains the upstream -SPAWN and SPAWN.INI strings. The previous PowerShell module snapshot was not a reliable cross-bitness observation; it does not establish that DirectDraw was absent. The eighth candidate uses native Toolhelp snapshots with the WOW64 module flag to distinguish the installed fixture-local renderer, a different loaded module, absence, and query failure. A bounded, read-only PID-scoped window inspection classifies known startup dialog messages without publishing raw text or capturing screenshots. The spawn.ini snapshot detects file modification, not proof of parsing. Native preflight tests the module enumeration and config-change detector; portable tests cover the message categories. Local Go tests, Windows x64 test cross-compilation and Windows vet passed. Game launch settings, firewall isolation, and all actual match acceptance gates are unchanged. The root cause and native RA1 match remain OPEN pending evidence from the next runner execution.

## G6A eighth attempt and isolated startup comparison (2026-12-02)

[Run 46800855647](https://github.com/xzcode/battle-ex/actions/runs/46800855647) passed both native WFP preflights, both peers' connected /24 and five TCP/UDP round trips, and the scoped game firewall checks. Both games timed out at the UDP 1234 ownership gate. Both native snapshots reported the fixture-local DirectDraw DLL, Winsock observed, two visible windows, one dialog, and unchanged spawn.ini. The dialog content was not identified. This proves neither successful spawn.ini parsing nor a render failure; native gameplay remains OPEN. Cleanup passed on both peers.

The next experiment is a separate Windows startup-only workflow, not a fourth mode of the dual-peer network coordinator. It downloads and checks the same pinned freeware installer, creates separate disposable copies, compares the current windowed GDI candidate with windowed automatic renderer selection if GDI does not reach the game-owned IPv4 UDP 1234 gate, and logs bounded game-PID-owned dialog captions with redaction of paths, addresses and long tokens. Exact executable-scoped IPv4 deny rules and dynamic IPv6 deny filters are installed and verified before each launch; no real remote peer, overlay room, public tunnel, gameplay input or game-file upload is involved. The two private spawn addresses are inert configuration values, not assigned interfaces or real peers. Success means only that the actual game reaches the owned socket stage in this isolated environment. A failure can still reflect the isolated environment; neither result certifies LAN discovery, joining or actual multiplayer. Cleanup always stops the exact game processes and removes only the fixture directories/rules. Windows cross-compilation, Windows vet and portable RA1 tests passed. The isolated native run is pending. The existing dual-peer workflow and all acceptance gates are unchanged.
