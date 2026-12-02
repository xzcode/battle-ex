# EX Battle: repository and display-name migration

On 2026-12-02 the existing repository was renamed to [xzcode/ex-battle](https://github.com/xzcode/ex-battle), retaining GitHub repository ID 1474142358 and existing history. The public product name is EX Battle. The former name Battle EX is a compatibility alias.

This is a naming-only change under the EX Series naming convention. Application window and desktop text, native dialogues, installer product name, new Windows CI artifact label, release title, README/documentation links, and repository-specific CI checks are updated. The repository-specific test branch retains its existing game acceptance status. No game is distributed, and no release is published.

## Compatibility locks

- Keep Tauri identifier `io.xzcode.battleex`, npm package `battle-ex-desktop`, Rust crate and executable `battle-ex` / `battle-ex.exe`, Java Maven coordinates `com.battleex:battle-ex-server`, and Go module `github.com/xzcode/battle-ex/agent`. These are internal identities, not current repository links. Internal Go imports continue to match go.mod. The shared engine repository has since been renamed in place to [xzcode/ex-network-core](https://github.com/xzcode/ex-network-core); its Go module path and pinned dependency revision remain unchanged.
- Keep SCM service ID `BattleEXNetwork`, pipe `BattleEXNetwork-v1`, first-install directory `Battle EX Network Service`, agent and relay executable names, existing Linux deployment paths, configuration/env keys, database names, schema, API and cryptographic signing domains (for example `battle-ex/snapshot/v1`), and local data keys.
- Keep the locked EX Brand asset manifest and original asset key `battle-ex` unchanged. Do not rename historical releases, tags, binary files or archived CI artifacts. The new workflow upload/download name is `ex-battle-windows-x64`; contained executables retain their existing names.
- Changing the Tauri productName affects new installer display names. Pin the previous MSI UpgradeCode, UUIDv5 DNS of `Battle EX.exe.app.x64`, explicitly according to the Tauri configuration reference (https://v2.tauri.app/reference/config/#upgradecode). Tauri productName may also affect installer directory/registry metadata; upgrade and NSIS migration must be checked on an actual existing installation before release. No automatic upgrade compatibility claim.
- Existing pinned historical-schema test binaries keep their original Maven artifact names. Do not treat the display-name migration as a schema or protocol migration.

Build/installer and existing-install upgrade verification remain separate gates. Do not publish a stable release based on a naming change.
