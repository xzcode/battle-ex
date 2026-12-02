# Native Windows game endpoint collection (G6B.2 tooling)

The read-only collector is ready for operator-driven game inspection. It does not launch a game, change network settings, inject code, install drivers, or capture packet payloads. It samples native CIM TCP/UDP tables filtered by the exact PID, verifies the expected executable path and stable process start time before and after each sample, and verifies the on-disk executable SHA-256 at both ends. It reports local endpoint addresses, ports, TCP remote category/port, elapsed time and sampling gaps. Remote IP addresses, full executable paths and process command lines are not included. Keep local address reports private unless reviewed/redacted.

## Use on each authorized disposable Windows desktop

1. Run an independently authorized matching game installation yourself. Locate the exact Meteor.exe PID in Task Manager or PowerShell, and note its absolute executable path. Do not run an unsigned download on shared development machines.
2. Open PowerShell (elevated only if needed for the CIM or process identity reads). From the repository run, substituting the actual PID/path and a new output file for each phase:

~~~powershell
pwsh -NoProfile -File scripts/collect-windows-game-endpoints.ps1 `
  -ProcessId 1234 -ExpectedExecutable 'C:\Games\Meteor\Meteor.exe' `
  -Phase HostLobby -OutputPath "$env:TEMP\meteor-a-host.json" `
  -DurationSeconds 20 -IntervalMilliseconds 500
~~~

3. Collect Idle, HostLobby, BrowserRefresh, Join, Match, Leave on both peers while doing the corresponding real game actions. Match can be sampled for 120 seconds. If necessary, specify the authorized peer with `-PeerAddress`; the report records only the category, not the remote IP. Reports cannot overwrite previous files. A missing PID, mismatched path, process restart, hash change or CIM failure is an error, not a successful sample.
4. Compare local UDP bindings and TCP state/port transitions across phases. A wildcard UDP bind does **not** prove outgoing broadcast, directed broadcast, multicast or unicast. For that gate, use separately authorized narrowly scoped local packet metadata observation of the fixture, retaining no payloads. Do not infer protocol, discovery ports, or support from socket ownership alone. Observe actual game lobby visibility and join independently.
5. Repeat the same observations over signed Battle EX relay and ICE rooms only after baseline LAN operation is proven. Do not alter the discovery profile before the actual traffic identifies a specific requirement.

The isolated `windows-game-endpoints-test.yml` workflow uses Python-created native loopback sockets on Windows only, verifies process ownership, a TCP connection and listener, UDP, hash, no overwrite, rejection of wrong identity and an exited process. It downloads no game content and opens no external game service. Its passing result would verify the collector, not Meteor.exe or game compatibility. Native Windows CI result must be recorded separately; the authorized dual-client game run is still open.
