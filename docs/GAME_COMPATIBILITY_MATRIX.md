# Windows LAN game compatibility and dual-peer acceptance

## Current acceptance boundary

The original Windows network CI passed one installed SCM service and one
real Windows Wintun adapter communicating with a simulated packet-queue
peer. It does not establish two native Windows game clients.

The new Dual Windows native peer acceptance workflow runs two separate
windows-2025 jobs and one disposable Ubuntu coordinator. Each Windows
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

| Gate | Status before first dual-run acceptance |
| --- | --- |
| Two installed native Windows service/Wintun peers | CI implemented, result pending |
| Native TCP and UDP via forced WSS relay | CI implemented, result pending |
| Directed broadcast receive on two Windows peers | Experimental CI measurement |
| Actual two-Windows direct ICE/NAT | Open; needs public UDP/STUN test path |
| Warcraft III LAN discover/join/gameplay | Open; exact lawful game binaries and interactive test |
| Red Alert 2 LAN/IPX/edition compatibility | Open |
| CS 1.6 dedicated server plus real Windows client | Open |
| Open-source game's real LAN multiplayer | Open; select lawful redistributable fixture |
| Commercial game result/anti-cheat certification | Open |

No commercial game binaries are downloaded, copied or distributed by
these tests. A successful network result is not a game compatibility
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
