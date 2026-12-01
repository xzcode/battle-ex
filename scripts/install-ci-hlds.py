#!/usr/bin/env python3
"""Download Valve's official anonymous CS 1.6 dedicated-server package.

Only for a disposable Windows CI host. No client app, account login,
third-party patch, game archive upload, or production installation.
"""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import urllib.request
import zipfile

ROOT = Path(__file__).resolve().parents[1]
URL = "https://steamcdn-a.akamaihd.net/client/installer/steamcmd.zip"
SHA256 = "7669b170dee42db8ee2273775ed7dfb2d173bdba1b849f70d2c7b379290bce13"
REQUIRED = ("hlds.exe", "cstrike/dlls/mp.dll", "cstrike/maps/de_dust2.bsp")


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def main():
    if (os.name != "nt" or os.environ.get("GITHUB_ACTIONS") != "true"
            or os.environ.get("RUNNER_OS") != "Windows"
            or os.environ.get("GITHUB_REPOSITORY") != "xzcode/battle-ex"
            or os.environ.get("GITHUB_REF") != "refs/heads/master"
            or os.environ.get("BATTLE_DUAL_MODE") != "hlds"
            or os.environ.get("BATTLE_DUAL_ROLE") != "a"):
        raise RuntimeError("HLDS installation restricted to disposable G4 host")
    work = Path(os.environ["RUNNER_TEMP"]) / "battle-ex-hlds-ci"
    work.mkdir(parents=True, exist_ok=False)
    steam = work / "steamcmd"
    steam.mkdir()
    install = work / "server"
    install.mkdir()
    archive = work / "steamcmd.zip"
    with urllib.request.urlopen(URL, timeout=40) as response:
        data = response.read(4 * 1024 * 1024 + 1)
    if hashlib.sha256(data).hexdigest() != SHA256:
        raise RuntimeError("official SteamCMD bootstrap archive digest mismatch")
    archive.write_bytes(data)
    with zipfile.ZipFile(archive) as z:
        entry = z.getinfo("steamcmd.exe")
        if entry.file_size > 4 * 1024 * 1024:
            raise RuntimeError("unexpected SteamCMD executable size")
        (steam / "steamcmd.exe").write_bytes(z.read(entry))

    # Anonymous Valve distribution, app 90 only. SteamCMD may return
    # success on an incomplete HLDS download; insist on actual files.
    env = {k:v for k,v in os.environ.items()
           if not k.upper().startswith(("BATTLE_", "GITHUB_", "ACTIONS_"))
           and k.upper() not in ("GH_TOKEN", "GITHUB_TOKEN")}
    command = [str(steam/"steamcmd.exe"), "+force_install_dir", str(install),
               "+login", "anonymous", "+app_set_config", "90", "mod", "cstrike",
               "+app_update", "90", "validate", "+quit"]
    complete = False
    for attempt in range(1, 4):
        log = work / f"steamcmd-{attempt}.log"
        try:
            with log.open("wb") as output:
                result = subprocess.run(command, cwd=steam, env=env, stdout=output,
                                        stderr=subprocess.STDOUT, timeout=240)
            raw = log.read_bytes()
            # SteamCMD sometimes needs multiple updates of app 90.
            success = b"Success! App '90' fully installed." in raw
            present = all((install/path).is_file() and (install/path).stat().st_size > 0
                          for path in REQUIRED)
            if result.returncode == 0 and success and present:
                complete = True
                break
            print(f"HLDS attempt {attempt}: exit={result.returncode}, complete={success}, required_files={present}",
                  flush=True)
        except subprocess.TimeoutExpired:
            print(f"HLDS attempt {attempt}: bounded download timeout", flush=True)
    if not complete:
        missing = [path for path in REQUIRED if not (install/path).is_file()]
        # These are anonymous installation logs, never publish account
        # state, config, binary files or an entire Steam directory.
        for log in sorted(work.glob("steamcmd-*.log")):
            print(log.name + " last download messages:")
            print(log.read_bytes()[-3000:].decode("utf-8", errors="replace"))
        raise RuntimeError(f"official app 90/cstrike installation incomplete; missing files: {missing}")

    # Only use 32-bit runtime libraries supplied by the same official
    # SteamCMD installation, and only if the dedicated server lacks them.
    # Never overwrite a server DLL or fetch one from an unofficial site.
    runtime = {}
    for name in ("steamclient.dll", "tier0_s.dll", "vstdlib_s.dll"):
        dest, source = install/name, steam/name
        origin = "server-depot"
        if not dest.exists() and source.is_file() and source.stat().st_size > 0:
            shutil.copyfile(source, dest)
            origin = "official-steamcmd"
        runtime[name] = {"origin": origin, "sha256": digest(dest)} if dest.is_file() and dest.stat().st_size > 0 else {"origin": "missing"}
        print(f"HLDS runtime {name}: {runtime[name]['origin']}", flush=True)
    for name in ("swds.dll", "steam_api.dll"):
        dest = install/name
        runtime[name] = {"origin": "server-depot", "sha256": digest(dest)} if dest.is_file() and dest.stat().st_size > 0 else {"origin": "missing"}
        print(f"HLDS runtime {name}: {runtime[name]['origin']}", flush=True)

    evidence = {"distribution": "Valve SteamCMD anonymous", "appId": 90, "mod": "cstrike",
                "bootstrapSHA256": SHA256, "files": {path: digest(install/path) for path in REQUIRED},
                "runtime": runtime}
    for manifest in (install/"steamapps/appmanifest_90.acf", steam/"steamapps/appmanifest_90.acf"):
        if manifest.is_file():
            raw = manifest.read_text(errors="replace")
            app = re.search(r'"appid"\s+"90"', raw)
            build = re.search(r'"buildid"\s+"([0-9]+)"', raw)
            if app and build:
                evidence["buildId"] = build.group(1)
                break
    out = ROOT/"artifacts/dual-peer-a"
    out.mkdir(parents=True, exist_ok=True)
    (out/"hlds-install.json").write_text(json.dumps(evidence, indent=2)+"\n")
    with Path(os.environ["GITHUB_ENV"]).open("a", encoding="utf-8") as stream:
        stream.write("BATTLE_CI_HLDS_DIR="+str(install)+"\n")
    print("PASS: official Valve SteamCMD installed app 90/cstrike; HLDS executable, game DLL and de_dust2 map verified",
          flush=True)
    if "buildId" in evidence:
        print("Installed HLDS build ID: "+evidence["buildId"], flush=True)

if __name__ == "__main__":
    main()
