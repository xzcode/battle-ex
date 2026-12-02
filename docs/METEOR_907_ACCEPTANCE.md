# G6B: Meteor Butterfly Sword .NET 9.07 — candidate acceptance

Status (2026-12-02): STATIC PREFLIGHT PASSED; NATIVE WINDOWS LAN / GAMEPLAY NOT RUN.
Baseline EX Battle master: `3b844ae227ae7ca83463bf1292f2cd5bd3f78cae`.
The last RA1 run [46688210747](https://github.com/xzcode/ex-battle/actions/runs/46688210747) failed all three fixture jobs; no new RA1 match acceptance is asserted. Previous native relay, ICE, Teeworlds and HLDS results remain recorded in GAME_COMPATIBILITY_MATRIX.md.

## Candidate inspection

A pre-existing locally stored 429,158,415-byte Inno Setup candidate reported internal version 9.07.16, setup data version 5.5.0.1 (Unicode). Its PE32 header has no Authenticode security directory. The candidate is not claimed to be publisher-signed, malware-free, or independently authorized for redistribution. SHA-256 identifies bytes; it is not proof of provenance.

| Item | SHA-256 |
| --- | --- |
| Installer | b86278ee25f4ae108f63f7696801dac858ff87ceaab54e2a9384aba8544c9318 |
| Final Simplified Chinese Meteor.exe (1,945,600 bytes) | baebb6d59e6da61e03660c57c31f842f8a3ec157f07d1e2f9bf8d78373a58619 |
| server.cfg (161 bytes) | 2111b22626d59e5429e9a66c19552a67faaff07db81dc36a78d96dc49a7fd3c4 |
| ddfix.dll (2,958,848 bytes) | 536d47c4d1015b031dd2ae2263c1ae987f16ca1aef31648e233b2dcede5be0aa |

The official innoextract 1.9 Linux archive was checked against the upstream SHA-256 manifest (008efe5011476ccc4aae17c3e22038b5a1bc5c7aad2b9d4d869537bf3874d21f) and published MD5. See https://constexpr.org/innoextract/files/innoextract-1.9/ . No claim of independent OpenPGP signature verification is made.

On an authorized Linux development host, the extractor ran under the unprivileged nobody account. The complete archive `--list --test --list-sizes` check exited zero. A separate targeted extraction selected the Simplified Chinese final Meteor.exe, server.cfg and ddfix.dll; overwritten entries exist, so the final selected bytes matter. The transient installer copies and extracted game files were removed after each check. No game executable, installer or bundled DirectX installer was run, and no game files were uploaded or committed.

Static PE inspection: Meteor.exe is x86 PE32 GUI; the import table includes WS2_32.dll, d3d8.dll, ddfix.dll, DINPUT.dll and DSOUND.dll. DirectPlay does not appear as an explicit imported DLL; dynamically loaded libraries and actual socket protocols remain unknown. The server.cfg file holds match rules (including player count and match duration) rather than a network endpoint. No port number, discovery codec, or IPX assumption is supported by this inspection.

## Native Windows acceptance

Use two independently authorized installations of the same licensed version on disposable Windows machines with an interactive desktop or an explicitly verified working game session. Do not publish game binaries, serials, archives, or publisher credentials as repository files, artifacts, or logs. Do not run the unsigned candidate on a shared developer host. Do not automatically fetch proprietary game content in a public workflow.

1. Verify executable version and SHA-256 on both Windows hosts; confirm the game launches and its LAN menu is usable. Check rendering/input separately from network acceptance.
2. Start a stock LAN room A on a baseline private LAN. Observe the actual game process UDP endpoints and TCP connections (e.g. Get-NetUDPEndpoint and Get-NetTCPConnection filtered by exact process ID), plus authorized local packet capture to distinguish unicast, multicast, broadcast, and legacy transport. Compare idle, lobby creation, browser refresh, join, and actual gameplay. Capture only fixture traffic and do not upload payloads. Record effective ports and adapter selection; do not guess them from Warcraft or RA1.
3. Create a private EX Battle room and reproduce the observed transport over the signed connected /24. Keep exact-peer authorization; add a narrow game discovery profile only if actual observed traffic requires it. Do not broaden generic broadcast or allow arbitrary external peers.
4. A creates a real room; B must see it in the actual LAN browser, join, load the same map, and exchange actual player inputs/state. Establish a same-session at least 120-second run separately over forced relay and direct ICE. Track any disconnect or resynchronization.
5. Only after both base paths succeed, test direct-to-relay failover with the actual game remaining in the same session. Record native socket ownership, authenticated overlay counters, and observed game state. Require room withdrawal and adapter cleanup. No simulated sockets, package checks, or TCP/UDP baseline alone count as game compatibility.

No native game run or game-specific production change was made in this preflight. Windows desktop/client entitlement and trusted acquisition are still open prerequisites.


## G6B.3 environment readiness follow-up (2026-12-02)

A contemporary report of InterServ's official announcement dated July 31, 2003 confirms that 9.07 Turbo was offered for free client download and public testing: https://games.sina.com.cn/newgames/2003/07/07314084.shtml . The 409.28 MiB local candidate matches the size and version description of a later community repack, but that is not an authenticated publisher checksum, evidence of perpetual permission, or a safety endorsement. No new game content has been acquired or uploaded.

Tokyo environment check: Linux x86_64, no /dev/kvm, 2 vCPU, about 427 MiB available RAM and 19 GiB free disk at the time of inspection. It is not suitable for two native Windows graphical VMs. Do not install emulation or replace the shared server OS.

The branch adds a read-only 32-bit native Windows probe (scripts/probe-windows-legacy-graphics.ps1), and a separate two-peer workflow (.github/workflows/windows-legacy-graphics-probe.yml) that tests the active interactive desktop and stock Direct3D 8 device creation and presentation. It does not execute the game, install wrappers, inject inputs, or download proprietary game content. The CI result was not available at the time of recording: remote status queries failed to establish an SSH session. Do not infer readiness or game compatibility from the commit alone.

G6B.3 remains OPEN. The next meaningful acceptance requires two authorized, functioning Windows game installations and observed in-game room discovery/join, not another synthetic TCP/UDP test. No production network policy was changed.


### Dual hosted Windows readiness: PASSED (2026-12-02)

[Run 46803306100](https://github.com/xzcode/ex-battle/actions/runs/46803306100), commit `aa70def3abb414fc717a747c62bff9b6992e9dc1`, completed both hosted windows-2025 jobs successfully. The logs of [peer A](https://github.com/xzcode/ex-battle/actions/runs/46803306100/job/143194940852) and [peer B](https://github.com/xzcode/ex-battle/actions/runs/46803306100/job/143194941300) independently confirm x86 process execution, active session 2, WinSta0/Default interactive input desktop, visible window, native system D3D8 creation, display mode and device HRESULT 0, and three successful Present calls. Thus hosted Windows runners are the chosen execution environment; Tokyo does not need a Windows VM and its KVM limitations are irrelevant to this execution plan.

These were native graphics probes, not game processes, and do not certify a particular game rendering wrapper or game menus. The existing candidate package has not yet been installed on a runner. G6B.3 remains open until authorized game inputs can be supplied without public distribution and both real game clients create/discover/join the same room. Reuse the verified dual-peer coordinator rather than adding another synthetic network acceptance test.


## First actual dual Windows game startup attempt (2026-12-02)

[Run 46819361441](https://github.com/xzcode/ex-battle/actions/runs/46819361441), commit `f8cf8e707f84e5c207ba8366d91e49d6c2cd59dc`, executed two hosted Windows game startup jobs. The existing local candidate was privately transferred, not downloaded anew from an unofficial site. A short-lived Tokyo endpoint verified GitHub-issued RS256 OIDC signatures with OpenSSL, issuer, audience, repository ID, exact branch/workflow/commit, hosted environment, first run attempt, token validity, replay and request budget. An unauthenticated package request was observed to receive 403 before activation. Server logs recorded both authenticated complete transfers. This was scoped to the single test run; the endpoint stopped and its temporary candidate copy was deleted after completion. The original locally held candidate remains unverified as to publisher provenance. No installer or game files were committed or uploaded to Actions artifacts.

Both [peer A](https://github.com/xzcode/ex-battle/actions/runs/46819361441/job/143248933891) and [peer B](https://github.com/xzcode/ex-battle/actions/runs/46819361441/job/143248933550) verified exact package size/hash and all three selected extracted file hashes. Both created and checked effective executable-scoped network block rules, completed Defender scanning with no reported detection, and actually created/resumed the restricted Meteor.exe process in a one-process kill-on-close job. Both recorded aliveAfter15s=false, windowVisible=false, startupPassed=false, exitCode=null. Neither supplied a game window or reached the LAN browser. Both cleanup steps succeeded. Defender results are not a proof of safety, and the restricted token/job is not a general malware sandbox.

This isolates the observed failure to actual startup after package/extraction and process creation. It does not establish whether the cause is a missing installer-created configuration, runtime dependency, renderer incompatibility, the restricted execution environment, or another game startup issue. The first observer did not retain a native process handle and did not capture a usable exit code; the next launch must record native exit status, elapsed process lifetime, and game-specific crash/module diagnostics before changing compatibility settings. No unmodified game room was created, discovered or joined. No production discovery profile, network protocol, or master branch change was made. G6B.3 remains open.


## Second startup attempt: archive comparison preparation failed (2026-12-02)

[Run 46837874667](https://github.com/xzcode/ex-battle/actions/runs/46837874667), commit `15200efd601eec0216f3ac37065e187b262f4ea6`, passed the Windows PowerShell parser and Python compile checks, private OIDC download, full archive extraction and exact enhanced binary/renderer/runtime/configuration hashes. Windows then raised FileNotFoundError while selecting the duplicate earlier entry after targeted extraction. The precise missing filename was not reported; native path matching or collision naming is a hypothesis, not a confirmed root cause. The process launch step was skipped. No exit code, crash event or game compatibility result was obtained in this attempt. Runner cleanup passed and the private endpoint was stopped and its temporary package removed.

Independent Linux extraction with collision renaming had verified two original archive entries: enhanced `baebb6d59e6da61e03660c57c31f842f8a3ec157f07d1e2f9bf8d78373a58619` (imports ddfix.dll) and earlier `289afb0aa44a47921d167fc24d6d404c60d6d00c299ac27d45fc61e16231b498` (imports DDRAW.dll). Neither hash establishes publisher origin or safe execution. The next preparation searches by verified SHA-256 rather than exact collision suffix, tries basename filtering then full collision extraction, and preserves the enhanced diagnostic even if the earlier comparison is unavailable. It does not change any game executable bytes, lower isolation, or publish game files. One hosted runner compares two distinct data directories, not two network peers. G6B.3 remains open.

The third attempt could not provision its temporary HTTPS Quick Tunnel: the provider returned HTTP 429, Tunnelstore request failed. No third Runner job was dispatched. Both locally staged package copies were confirmed removed, and the original candidate retained. The collision fix is committed without triggering a workflow using an expired endpoint; it still requires native CI. The rate-limit failure is an infrastructure blocker, not a game failure.


## Post-rename restart and transport blocker (2026-12-02)

The G6B.3 branch was resumed under the actual renamed repository `xzcode/ex-battle` (unchanged repository ID 1474142358). The temporary OIDC transfer service was adjusted to the canonical repository identity without weakening the signature, repository, workflow, commit, run, replay or request-budget checks. The first Quick Tunnel registered a connector but its external health check did not reach the verified service before its bounded deadline. A second provisioning attempt returned HTTP 429. No new game-startup run was triggered. Temporary package copies from both attempts were removed; the existing local candidate remains unchanged. Stop requesting new Quick Tunnels on provider rate limits rather than repeatedly attempting to allocate endpoints.

Independent read-only archive extraction again verified both original executable hashes (enhanced `baebb6d59e6da61e03660c57c31f842f8a3ec157f07d1e2f9bf8d78373a58619`, earlier `289afb0aa44a47921d167fc24d6d404c60d6d00c299ac27d45fc61e16231b498`). The native x86 system-import diagnosis checks the actual Windows Server runner's system DLL loader and a few observed imported symbols, registry-key presence and ANSI code page without the candidate package. The game-supplied renderer DLLs are intentionally not loaded. This targeted diagnostic cannot prove game startup, dependency initialization in the game context, or LAN compatibility. G6B.3 remains open; the next actual launch must still compare the exact candidate variants and retain native exit status.


### Native system import diagnosis result

[Run 46859165965](https://github.com/xzcode/ex-battle/actions/runs/46859165965) (commit `db4c416136a208921122db42865d8f80dbe5af34`): PASS on hosted Windows. All listed direct OS x86 DLLs loaded from system paths, including `snmpapi.dll` and `msvcp60.dll`; the three observed Direct3D/DirectInput exports resolved. Both missing-import lists were empty. The runner ANSI code page is 1252, and the read-only 32-bit HKLM InterServ Meteor key check returned false. This rules out simple absence of the inspected system DLLs, not application-local DLL initialization, runtime behavior, missing installer-created settings or encoding issues. The initial system-language P/Invoke used a 32-bit return rather than LANGID's 16-bit return; its logged language ID is not valid evidence and the signature has been corrected. No game package, game launch, lobby or gameplay was exercised. The actual launch comparison remains blocked by the temporary transfer provider's health-check failure/HTTP 429. Do not add random registry values, DLL shims or change system locale as a claimed fix without evidence.


## Private transfer alternative and current startup blocker (2026-12-02)

The temporary direct TLS endpoint on Tokyo passed local TLS verification but its selected external port timed out from the authorized Seoul host. The separately bounded Seoul port-443 reachability probe also timed out from Tokyo. No firewall or existing service was modified. Both listeners stopped; the temporary candidate copy and TLS private key were removed. No package was copied to Seoul.

Gateway's normal remote-transfer operation completed the exact 429158415-byte candidate with the existing package SHA-256. Its short-lived bearer link was encrypted to the one-time 3072-bit RSA public key from the exact hosted Windows run [46861384381](https://github.com/xzcode/ex-battle/actions/runs/46861384381) (commit `6604e432851aacfb2ed2ede70e4237288bc64fa4`). The controller verified run identity from the public key artifact and used RSA-OAEP with SHA-256; only ciphertext was delivered through the repository. The run created its key, received/decrypted the envelope, then failed with HTTPError while attempting the provider download. No package hash verification, extraction or actual game process was reached in that run. A separate HEAD request using the provider link from the authorized source host returned HTTP 403; this is an observed access denial, not proof of the precise cause or of the GET status in the Runner. The Gateway artifact was explicitly expired/revoked. Runner cleanup of game files and one-time keys succeeded. The ciphertext is removed from the active branch; historical ciphertext has no surviving Runner private key or usable provider link. No game binaries or plaintext download URI were committed or uploaded as GitHub artifacts.

The preparation script now reports the numeric HTTP status without exposing the URI or response body and does not retry denied, missing/expired or rate-limited links. No attempt to bypass provider access restrictions is authorized. Native startup and LAN join remain untested after the previous launch failure; G6B.3 remains OPEN. An authorized, reachable private fixture source (or an authorized interactive Windows machine with the exact game already installed) is required to continue the actual comparison. Do not add additional synthetic network or graphics probes to claim progress toward actual game acceptance.
