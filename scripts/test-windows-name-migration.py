#!/usr/bin/env python3
"""Native NSIS migration gate using the actual previous CI installer.

Only disposable hosted Windows runners. No service installation, tunnel,
credentials, network enrollment or automatic registry/data deletion.
"""
import ctypes
from ctypes import wintypes
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
import uuid
import winreg

assert sys.platform == "win32"
assert os.environ.get("GITHUB_ACTIONS") == "true"
assert os.environ.get("RUNNER_ENVIRONMENT") == "github-hosted"
assert os.environ.get("GITHUB_REPOSITORY") == "xzcode/ex-battle"
assert os.environ.get("GITHUB_REF") == "refs/heads/master"

OLD, NEW = "Battle EX", "EX Battle"
BASE = r"Software\Microsoft\Windows\CurrentVersion\Uninstall"
EXE, AGENT = "battle-ex.exe", "battle-agent.exe"

def require(value, message):
    if not value:
        raise RuntimeError(message)

def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()

def installed(name):
    found = []
    for hive in (winreg.HKEY_CURRENT_USER, winreg.HKEY_LOCAL_MACHINE):
        for view in (winreg.KEY_WOW64_32KEY, winreg.KEY_WOW64_64KEY):
            try:
                with winreg.OpenKey(hive, BASE + "\\" + name, 0,
                                    winreg.KEY_READ | view) as key:
                    found.append(winreg.QueryValueEx(key, "UninstallString")[0])
            except FileNotFoundError:
                continue
    return sorted(set(found))

def one_installer(root):
    checks = {}
    for line in (root / "SHA256SUMS").read_text(encoding="utf-8").splitlines():
        match = re.fullmatch(r"([a-fA-F0-9]{64})  (.+)", line)
        require(match is not None, "Invalid manifest")
        sha, relative = match.groups()
        p = root / relative
        require(not Path(relative).is_absolute() and ".." not in Path(relative).parts
                and p.resolve().is_relative_to(root.resolve()) and p.is_file()
                and not p.is_symlink() and digest(p) == sha.lower(),
                "Artifact manifest verification failed")
        require(relative not in checks, "Duplicate checksum")
        checks[relative] = sha.lower()
    files = sorted(root.glob("*-setup.exe"))
    require(len(files) == 1 and files[0].name in checks, "Expected one verified NSIS setup")
    require(AGENT in checks, "Sidecar checksum missing")
    return files[0], checks[AGENT]

def install(setup, directory):
    command = subprocess.list2cmdline([str(setup), "/S"]) + " /D=" + str(directory)
    return subprocess.run(command, executable=str(setup), timeout=240).returncode

def wait_for(fn, message, timeout=40):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        if fn():
            return
        time.sleep(.25)
    require(False, message)

def remove_known(root, name):
    uninstall = root / "uninstall.exe"
    # Run only the fixture's known installed uninstaller, not a string from the registry.
    if uninstall.is_file():
        subprocess.run([str(uninstall), "/S"], timeout=180, check=True)
        wait_for(lambda: not (root / EXE).exists() and not installed(name),
                 "Native uninstaller did not remove the expected app")
    require(not (root / EXE).exists(), "Executable remains after cleanup")

user32 = ctypes.WinDLL("user32", use_last_error=True)
ENUM = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND, wintypes.LPARAM)
user32.EnumWindows.argtypes = (ENUM, wintypes.LPARAM)
user32.EnumWindows.restype = wintypes.BOOL
user32.GetWindowThreadProcessId.argtypes = (wintypes.HWND, ctypes.POINTER(wintypes.DWORD))
user32.GetWindowThreadProcessId.restype = wintypes.DWORD
user32.IsWindowVisible.argtypes = (wintypes.HWND,)
user32.IsWindowVisible.restype = wintypes.BOOL
user32.GetWindowTextW.argtypes = (wintypes.HWND, wintypes.LPWSTR, ctypes.c_int)
user32.GetWindowTextW.restype = ctypes.c_int

def visible_window(pid, title):
    found = []
    @ENUM
    def visit(hwnd, _):
        owner = wintypes.DWORD()
        user32.GetWindowThreadProcessId(hwnd, ctypes.byref(owner))
        if owner.value == pid and user32.IsWindowVisible(hwnd):
            text = ctypes.create_unicode_buffer(512)
            user32.GetWindowTextW(hwnd, text, len(text))
            if text.value == title:
                found.append(hwnd)
        return True
    user32.EnumWindows(visit, 0)
    return bool(found)

def main():
    require(len(sys.argv) == 4, "legacy artifact, new artifact and evidence path required")
    legacy_setup, legacy_agent = one_installer(Path(sys.argv[1]).resolve())
    new_setup, new_agent = one_installer(Path(sys.argv[2]).resolve())
    evidence = Path(sys.argv[3])
    evidence.parent.mkdir(parents=True, exist_ok=True)
    report = {"schema": "ex-battle.nsis-name-migration.v1",
              "legacyRun": 46802158479, "legacyInstallerSha256": digest(legacy_setup),
              "candidateInstallerSha256": digest(new_setup), "passed": False}
    require(not installed(OLD) and not installed(NEW), "Runner already has an installation")
    with tempfile.TemporaryDirectory(prefix="ex-battle-name-", dir=os.environ["RUNNER_TEMP"]) as t:
        root = Path(t)
        old, new = root / "legacy", root / "current"
        state = []
        proc = None
        try:
            require(install(legacy_setup, old) == 0, "Previous actual installer failed")
            require((old / EXE).is_file() and (old / AGENT).is_file()
                    and digest(old / AGENT) == legacy_agent and installed(OLD), "Previous installation missing")
            before = digest(old / EXE)
            report["legacyInstalled"] = True
            marker = uuid.uuid4().hex
            for env in ("APPDATA", "LOCALAPPDATA"):
                p = Path(os.environ[env]) / "io.xzcode.battleex" / ("naming-ci-" + marker + ".txt")
                p.parent.mkdir(parents=True, exist_ok=True)
                p.write_text(marker, encoding="ascii")
                state.append(p)
            def preserved():
                return all(p.is_file() and p.read_text(encoding="ascii") == marker for p in state)

            rc = install(new_setup, new)
            report["duplicateInstallExitCode"] = rc
            require(rc != 0 and not (new / EXE).exists() and not installed(NEW),
                    "New installer allowed a duplicate legacy installation")
            require(installed(OLD) and digest(old / EXE) == before and preserved(),
                    "Legacy installation or application data changed")
            report["legacyGuardPassed"] = True

            # Simulate the documented user-directed migration: uninstall only
            # the old app, without the optional delete-data checkbox.
            remove_known(old, OLD)
            require(not installed(OLD) and preserved(), "Legacy uninstall lost application data")
            report["legacyUninstallPreservedData"] = True
            require(install(new_setup, new) == 0, "New installer failed after legacy uninstall")
            require((new / EXE).is_file() and (new / AGENT).is_file()
                    and digest(new / AGENT) == new_agent and installed(NEW)
                    and not installed(OLD) and preserved(), "New installation or data verification failed")
            report["newInstalled"] = True
            proc = subprocess.Popen([str(new / EXE)], cwd=new)
            wait_for(lambda: proc.poll() is None and visible_window(proc.pid, NEW),
                     "EX Battle native window did not appear", timeout=50)
            time.sleep(2)
            require(proc.poll() is None and visible_window(proc.pid, NEW), "New app exited")
            report["nativeTitleVerified"] = True
            proc.terminate()
            proc.wait(timeout=15)
            proc = None
            remove_known(new, NEW)
            require(not installed(NEW) and preserved(), "New uninstall lost application data")
            report["newUninstallPreservedData"] = True
            report["passed"] = True
        finally:
            if proc is not None and proc.poll() is None:
                proc.terminate()
                proc.wait(timeout=15)
            try:
                remove_known(new, NEW)
                remove_known(old, OLD)
            finally:
                for p in state:
                    p.unlink(missing_ok=True)
                evidence.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
                print(json.dumps(report, indent=2), flush=True)
    require(report["passed"], "Migration gate failed")

if __name__ == "__main__":
    main()
