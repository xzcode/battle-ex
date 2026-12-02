#!/usr/bin/env python3
"""Extract the reviewed freeware RA1 multiplayer distribution in a disposable CI VM.
No installer or CnCNet online client is executed. No game files become artifacts.
"""
import hashlib
import http.client
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import time
import urllib.error
import urllib.parse
import urllib.request
import zipfile

ROOT = Path(__file__).resolve().parents[1]
PACKAGE = ("https://downloads.cncnet.org/RedAlert1_Online_Installer.exe",
           "9fa4dc2a3c2daaceef010832bf1b3d7fbb9f7e3a8e7b72c7642bbb2dde299a16", 32 * 1024 * 1024)
EXTRACTOR = ("https://github.com/dscharrer/innoextract/releases/download/1.9/innoextract-1.9-windows.zip",
             "6989342c9b026a00a72a38f23b62a8e6a22cc5de69805cf47d68ac2fec993065", 2 * 1024 * 1024)
FILES = {
    "ra95-spawn.exe": "28babe3f366d1919a5394804b4100f8ac67d0b6028a1112401c348e7f018c8a4",
    "ddraw.dll": "ddd8d0d42cbe0f652545f2e9acbfa73ec9c71d82ad0a71b0761b36aae8ce6cf1",
    "main.mix": "2e3f21e6007b679585647aecc0414abebc50a2c0bca28c6fabb26983e4e3225a",
    "redalert.mix": "bc6e6578b21c8ab3068fb66ab4b1efd4104d8e1adfac3c5e15f2bc8ef908bda8",
    "spawn.xdp": "96729267acdb1ba594bc7fc6bb9d4ac256d8f85dfa6e02a6b6c9387f71d8a30e",
    "spawn1.mix": "6c09c0b7234be370007551689cb3c8547369f5774dc5782b3020a12cbb0ed8e9",
    "Maps/Standards/scm02ea.mpr": "905b9fd1b4a114df887204dbe5a473a8ef472d8e7a4519ba34c246360769b9ff",
}

def download(spec, path):
    """Obtain a fresh, bounded response from the pinned public origin.

    GitHub release assets redirect to short-lived signed URLs. A cached
    redirect can return HTTP 618 (jwt:expired). Restart at the release
    URL, not the expired redirect, with a unique cache-busting query.
    Never accept new bytes on the basis of a retry or print signed URLs.
    """
    url, expected, limit = spec
    origin = urllib.parse.urlsplit(url)
    github_release = (origin.scheme == "https" and origin.netloc == "github.com"
                      and "/releases/download/" in origin.path)
    for attempt in range(1, 5):
        request_url = url
        if github_release:
            query = urllib.parse.parse_qsl(origin.query, keep_blank_values=True)
            query.append(("ci_download", secrets.token_hex(8)))
            request_url = urllib.parse.urlunsplit(origin._replace(query=urllib.parse.urlencode(query)))
        request = urllib.request.Request(request_url, headers={
            "Cache-Control": "no-cache, no-store, max-age=0",
            "Pragma": "no-cache",
            "User-Agent": "EX-Battle-disposable-CI",
        })
        try:
            with urllib.request.urlopen(request, timeout=45) as response:
                data = response.read(limit + 1)
        except urllib.error.HTTPError as exc:
            code = exc.code
            exc.close()
            retryable = code in (408, 425, 429, 618) or 500 <= code <= 599
            # A release-host 401/403 can also be an expired signed redirect.
            if github_release and code in (401, 403):
                retryable = True
            reason = f"HTTP {code}"
            if not retryable:
                raise RuntimeError(f"RA1 download rejected ({reason})") from None
        except (OSError, http.client.HTTPException) as exc:
            reason = type(exc).__name__
        else:
            if len(data) > limit or hashlib.sha256(data).hexdigest() != expected:
                # A changed or oversized package is an integrity failure,
                # not a transient transport failure. Never retry/accept it.
                raise RuntimeError("reviewed RA1 distribution/extractor digest mismatch")
            path.write_bytes(data)
            return
        if attempt == 4:
            raise RuntimeError(f"RA1 download unavailable after four attempts ({reason})") from None
        print(f"RA1 download retry {attempt}/3: {reason}", flush=True)
        time.sleep(2 ** (attempt - 1))

def verify_game_components(game):
    """Verify every reviewed file from the pinned distribution.

    Kept platform-independent so the exact downloaded package can be
    checked before publishing a new CI fixture. Never accept a changed
    component based solely on the installer's own checksum.
    """
    actual = {}
    for name, expected in FILES.items():
        path = game/name
        with path.open("rb") as stream:
            digest = hashlib.file_digest(stream, "sha256").hexdigest()
        if digest != expected:
            raise RuntimeError(f"unexpected game component: {name}; expected={expected}, actual={digest}")
        actual[name] = digest
    return actual

def main():
    role = os.environ.get("BATTLE_DUAL_ROLE")
    if (os.name != "nt" or os.environ.get("GITHUB_ACTIONS") != "true"
        or os.environ.get("RUNNER_OS") != "Windows"
        or os.environ.get("GITHUB_REPOSITORY") != "xzcode/ex-battle"
        or os.environ.get("GITHUB_REF") != "refs/heads/master"
        or os.environ.get("BATTLE_DUAL_MODE") != "ra1" or role not in ("a", "b")):
        raise RuntimeError("RA1 fixture restricted to disposable Windows CI")
    work = Path(os.environ["RUNNER_TEMP"]) / "battle-ex-ra1-ci"
    work.mkdir(parents=True, exist_ok=False)
    package, archive = work/"ra1-installer.exe", work/"extractor.zip"
    try:
        download(PACKAGE, package)
        download(EXTRACTOR, archive)
        with zipfile.ZipFile(archive) as z:
            data = z.read("innoextract.exe")
            if len(data) > 4 * 1024 * 1024:
                raise RuntimeError("unexpected extractor size")
            (work/"innoextract.exe").write_bytes(data)
        env = {k:v for k,v in os.environ.items()
               if not k.upper().startswith(("BATTLE_", "GITHUB_", "ACTIONS_"))
               and k.upper() not in ("GH_TOKEN", "GITHUB_TOKEN")}
        subprocess.run([str(work/"innoextract.exe"), "--extract", "--test",
                        "--no-extract-unknown", "--output-dir", str(work/"unpacked"), str(package)],
                       cwd=work, env=env, timeout=120, check=True,
                       stdout=subprocess.DEVNULL)
        game = work/"unpacked/app"
        actual = verify_game_components(game)
        # Only these structured hashes are uploaded, never the executable,
        # game assets, actual replay or installer.
        out = ROOT/"artifacts"/("dual-peer-"+role)
        out.mkdir(parents=True, exist_ok=True)
        (out/"ra1-install.json").write_text(json.dumps({"role":role,
            "distribution":"CnCNet Red Alert 1 freeware multiplayer package",
            "packageSHA256":PACKAGE[1],"files":actual},indent=2)+"\n")
        with Path(os.environ["GITHUB_ENV"]).open("a", encoding="utf-8") as f:
            f.write("BATTLE_CI_RA1_DIR="+str(game)+"\n")
        package.unlink()
        archive.unlink()
        (work/"innoextract.exe").unlink()
        print("PASS: extracted hash-pinned original Red Alert 1 multiplayer executable, assets and Middle Mayhem map")
    except BaseException:
        shutil.rmtree(work, ignore_errors=True)
        raise

if __name__ == "__main__":
    main()
