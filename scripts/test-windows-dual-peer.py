#!/usr/bin/env python3
"""Disposable Windows runner: generate a per-job key and exercise native networking."""
import base64
import csv
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import urllib.request
import zipfile

ROOT = Path(__file__).resolve().parents[1]
assert os.name == "nt" and os.environ.get("GITHUB_ACTIONS") == "true" and os.environ.get("RUNNER_OS") == "Windows"
assert os.environ.get("GITHUB_REPOSITORY") == "xzcode/battle-ex" and os.environ.get("GITHUB_REF") == "refs/heads/master"
mode = os.environ.get("BATTLE_DUAL_MODE", "relay")
assert mode in ("relay", "ice", "game", "game-ice", "hlds", "ra1")
role = os.environ["BATTLE_DUAL_ROLE"]
assert role in ("a", "b")
run, attempt, sha = (os.environ[x] for x in ("GITHUB_RUN_ID", "GITHUB_RUN_ATTEMPT", "GITHUB_SHA"))
work = Path(os.environ["RUNNER_TEMP"]) / ("battle-dual-" + role)
private = work / "private.pem"
published = work / "public"
openssl = shutil.which("openssl") or str(Path(os.environ["ProgramFiles"]) / "Git/usr/bin/openssl.exe")
PS = Path(os.environ["SystemRoot"]) / "System32/WindowsPowerShell/v1.0/powershell.exe"
OUT = ROOT / "artifacts" / ("dual-peer-" + role)
WINTUN_URL = "https://www.wintun.net/builds/wintun-0.14.1.zip"
WINTUN_HASH = "07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51"

def checked(*args, **kw):
    return subprocess.run([str(x) for x in args], check=True, **kw)

def sha256(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()

def ps_env():
    e = {k.upper():v for k,v in os.environ.items()}
    e["PSMODULEPATH"] = os.pathsep.join([str(PS.parent/"Modules"), str(Path(e["PROGRAMFILES"])/"WindowsPowerShell/Modules")])
    return e

def ps(script):
    encoded = base64.b64encode(("$ErrorActionPreference='Stop'; "+script).encode("utf-16-le")).decode()
    checked(PS,"-NoLogo","-NoProfile","-NonInteractive","-EncodedCommand",encoded,env=ps_env())

def generate():
    published.mkdir(parents=True, exist_ok=False)
    checked(openssl,"genpkey","-algorithm","RSA","-pkeyopt","rsa_keygen_bits:3072","-out",private,
            stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
    checked(openssl,"pkey","-in",private,"-pubout","-out",published/"public.pem")
    machine = hashlib.sha256((os.environ.get("RUNNER_NAME","")+"|"+os.environ.get("COMPUTERNAME","")).encode()).hexdigest()
    (published/"peer.json").write_text(json.dumps({"run":run,"attempt":attempt,"sha":sha,"mode":mode,"role":role,"machine":machine}))
    print("PASS: ephemeral public-key artifact prepared")

def test(manifest_path):
    manifest = json.loads(Path(manifest_path).read_text())
    assert (manifest["run"],manifest["attempt"],manifest["sha"],manifest["mode"]) == (run,attempt,sha,mode)
    origin, issuer = manifest["origin"],manifest["issuer"]
    assert re.fullmatch(r"https://[a-z0-9-]+\.trycloudflare\.com",origin)
    assert re.fullmatch(r"[a-f0-9]{64}",issuer)
    cipher = base64.b64decode(manifest["encrypted"][role],validate=True)
    assert len(cipher) == 384
    raw = checked(openssl,"pkeyutl","-decrypt","-inkey",private,
        "-pkeyopt","rsa_padding_mode:oaep","-pkeyopt","rsa_oaep_md:sha256",
        "-pkeyopt","rsa_mgf1_md:sha256",input=cipher,capture_output=True).stdout
    private.unlink()
    account = json.loads(raw)
    del raw
    env = dict(os.environ,BATTLE_DUAL_GAME_EVIDENCE=str(OUT),BATTLE_DUAL_MODE=mode,BATTLE_DUAL_ORIGIN=origin,BATTLE_DUAL_ISSUER=issuer,BATTLE_WINDOWS_DUAL_TEST="true")
    for k,field,pattern in [
        ("TOKEN","token",r"[A-Za-z0-9_-]{43}"),("USER","userId",r"[a-f0-9-]{36}"),
        ("PEER","peerId",r"[a-f0-9-]{36}"),("ROOM","roomId",r"[a-f0-9-]{36}"),("NONCE","nonce",r"[a-f0-9]{32}")]:
        assert re.fullmatch(pattern,account[field])
        env["BATTLE_DUAL_"+k]=account[field]
    del account
    # Native service test uses the existing runner account. Standard-user
    # authorization is exercised by the separate single-VM fixture.
    ps("if ((Get-Service BattleEXNetwork -ErrorAction SilentlyContinue) -or (Test-Path (Join-Path $env:ProgramFiles 'Battle EX Network Service'))) { throw 'Existing service/state; refusing test' }")
    sid = list(csv.reader(checked("whoami","/user","/fo","csv","/nh",capture_output=True,text=True).stdout.strip().splitlines()))[0][1]
    assert re.fullmatch(r"S-1-5-21-[0-9-]+",sid)
    agent = ROOT/"agent/bin/battle-agent.exe"
    OUT.mkdir(parents=True,exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="battle-dual-driver-") as temp:
        d = Path(temp)
        archive = d/"wintun.zip"
        with urllib.request.urlopen(WINTUN_URL,timeout=45) as res,archive.open("wb") as out:
            shutil.copyfileobj(res,out)
        assert sha256(archive)==WINTUN_HASH,"official Wintun ZIP digest mismatch"
        dll=d/"wintun.dll"
        with zipfile.ZipFile(archive) as z:
            dll.write_bytes(z.read("wintun/bin/amd64/wintun.dll"))
        installed = False
        try:
            checked(PS,"-NoLogo","-NoProfile","-NonInteractive","-File",ROOT/"deploy/windows/install-network-service.ps1",
                "-AgentPath",agent,"-AgentSha256",sha256(agent),"-WintunPath",dll,"-WintunSha256",sha256(dll),
                "-Origin",origin,"-Issuer",issuer,"-AllowedUserSid",sid,env=ps_env())
            installed = True
            checked("go","test","-v","-count=1","-timeout=660s","-run","^TestWindowsDualNativePeer$","./internal/serviceipc",
                cwd=ROOT/"agent",env=env)
            (OUT/"result.txt").write_text("PASS: native peer TCP/UDP, transport fixture, membership withdrawal and adapter cleanup (see coordinator evidence for direct-path gate).\n")
        except BaseException:
            # A fatal Go runtime error bypasses t.Cleanup/defer. Notify
            # only the authenticated CI coordinator, without printing
            # the origin, token, or exception body.
            if mode == "ra1":
                try:
                    req = urllib.request.Request(origin+"/ci/result",
                        data=json.dumps({"role":role,"ok":False}).encode(),
                        headers={"Authorization":"Bearer "+env["BATTLE_DUAL_TOKEN"],
                                 "Content-Type":"application/json"}, method="POST")
                    with urllib.request.urlopen(req,timeout=6) as response:
                        if response.status == 200:
                            print("PASS: RA1 outer runner reported terminal test failure",flush=True)
                except (OSError,ValueError):
                    print("OPEN: RA1 terminal failure notification unavailable",flush=True)
            raise
        finally:
            if installed:
                checked(PS,"-NoLogo","-NoProfile","-NonInteractive","-File",ROOT/"deploy/windows/uninstall-network-service.ps1",env=ps_env())

if __name__ == "__main__":
    if sys.argv[1] == "key":
        generate()
    elif sys.argv[1] == "test":
        test(sys.argv[2])
    else:
        raise SystemExit("use key or test")
