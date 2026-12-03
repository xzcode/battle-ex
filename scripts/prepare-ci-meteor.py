#!/usr/bin/env python3
"""Private, exact-hash Meteor candidate transfer/extraction for hosted CI.
Only the specified OIDC workflow may use the temporary endpoint. No game
content or bearer tokens are written to GitHub artifacts or logs.
"""
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import ssl
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import zipfile

SIZE = 429158415
PACKAGE_SHA = "b86278ee25f4ae108f63f7696801dac858ff87ceaab54e2a9384aba8544c9318"
FILES = {
    "Meteor.exe": "baebb6d59e6da61e03660c57c31f842f8a3ec157f07d1e2f9bf8d78373a58619",
    "ddfix.dll": "536d47c4d1015b031dd2ae2263c1ae987f16ca1aef31648e233b2dcede5be0aa",
    "server.cfg": "2111b22626d59e5429e9a66c19552a67faaff07db81dc36a78d96dc49a7fd3c4",
    "D3DX9_43.dll": "0b28546be22c71834501f7d7185ede5d79742457331c7ee09efc14490dd64f5f",
}
EXTRACTOR = ("https://github.com/dscharrer/innoextract/releases/download/1.9/innoextract-1.9-windows.zip",
             "6989342c9b026a00a72a38f23b62a8e6a22cc5de69805cf47d68ac2fec993065", 2 * 1024 * 1024)
ROLE = os.environ.get("BEX_METEOR_ROLE")
ROOT = Path(os.environ["RUNNER_TEMP"]) / "battle-ex-meteor-ci"
LOCAL_FIXTURE = os.environ.pop("BEX_RCM_LOCAL_FIXTURE", "")
PRIVATE_URL = os.environ.pop("BEX_PRIVATE_FIXTURE_URL", "")
ENDPOINT = os.environ.get("BEX_METEOR_ENDPOINT", "")
AUDIENCE = os.environ.get("BEX_METEOR_AUDIENCE", "")
PINNED_CA_SHA256 = os.environ.get("BEX_METEOR_PINNED_CA_SHA256", "")
if (os.name != "nt" or os.environ.get("GITHUB_ACTIONS") != "true" or
    os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted" or
    os.environ.get("GITHUB_REPOSITORY") != "xzcode/ex-battle" or
    os.environ.get("GITHUB_REF") != "refs/heads/test/meteor-907-preflight" or ROLE not in ("a","b")):
    raise RuntimeError("restricted to the specified hosted Windows CI")
if LOCAL_FIXTURE:
    if LOCAL_FIXTURE != "1" or PRIVATE_URL or ENDPOINT or PINNED_CA_SHA256:
        raise RuntimeError("invalid local fixture mode")
elif PRIVATE_URL:
    if PINNED_CA_SHA256:
        raise RuntimeError("conflicting fixture transport configuration")
    u = urllib.parse.urlsplit(PRIVATE_URL)
    if (u.scheme != "https" or not u.hostname
            or not __import__("re").fullmatch(r"usr-[a-z0-9]+\.gatewayusercontent\.com",u.hostname)
            or u.netloc != u.hostname or u.fragment or not u.path):
        raise RuntimeError("invalid private fixture link")
else:
    u = urllib.parse.urlsplit(ENDPOINT)
    if PINNED_CA_SHA256:
        if (u.scheme != "https" or u.hostname != "43.167.25.223" or
                u.port != 19087 or u.netloc != "43.167.25.223:19087" or u.path or u.query or u.fragment):
            raise RuntimeError("unexpected direct fixture endpoint")
    elif u.scheme != "https" or not u.hostname or not u.hostname.endswith(".trycloudflare.com") or u.netloc != u.hostname or u.path or u.query or u.fragment:
        raise RuntimeError("invalid temporary HTTPS endpoint")

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise RuntimeError("redirect not allowed on authenticated transfer")

opener = urllib.request.build_opener(NoRedirect())
fixture_opener = opener
if PINNED_CA_SHA256:
    pem = Path(__file__).with_name("meteor-fixture-public-ca.pem")
    if hashlib.sha256(ssl.PEM_cert_to_DER_cert(pem.read_text(encoding="ascii"))).hexdigest() != PINNED_CA_SHA256:
        raise RuntimeError("direct fixture certificate digest mismatch")
    context = ssl.create_default_context(cafile=str(pem))
    context.minimum_version = ssl.TLSVersion.TLSv1_2
    fixture_opener = urllib.request.build_opener(NoRedirect(), urllib.request.HTTPSHandler(context=context))
    # The GitHub OIDC token endpoint uses the normal system trust store.
    # This temporary certificate is trusted only by the fixture HTTPS client.


class HTTPSOnlyRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        u = urllib.parse.urlsplit(newurl)
        if u.scheme != "https" or not u.hostname or u.username or u.password:
            raise RuntimeError("non-HTTPS transfer redirect rejected")
        return super().redirect_request(req,fp,code,msg,headers,newurl)

private_opener = urllib.request.build_opener(HTTPSOnlyRedirect())

def token():
    url = os.environ["ACTIONS_ID_TOKEN_REQUEST_URL"]
    req = urllib.request.Request(url + ("&" if "?" in url else "?") + urllib.parse.urlencode({"audience": AUDIENCE}),
        headers={"Authorization":"Bearer " + os.environ["ACTIONS_ID_TOKEN_REQUEST_TOKEN"], "Accept":"application/json"})
    with opener.open(req, timeout=20) as response:
        return json.load(response)["value"]

def request(path, data=None, content_type=None, role=None):
    if PRIVATE_URL:
        if path != "/package" or data is not None:
            raise RuntimeError("private fixture link permits only package download")
        return private_opener.open(urllib.request.Request(PRIVATE_URL,headers={"Cache-Control":"no-cache, no-store"}),timeout=90)
    headers = {"Authorization": "Bearer " + token(), "Cache-Control":"no-cache, no-store"}
    if content_type: headers["Content-Type"]=content_type
    return fixture_opener.open(urllib.request.Request(ENDPOINT + path + "/" + (role or ROLE),data=data,headers=headers),timeout=90)

def digest(path):
    with path.open("rb") as f: return hashlib.file_digest(f,"sha256").hexdigest()

def prepare():
    ROOT.mkdir(parents=True, exist_ok=False)
    package = ROOT / "candidate.exe"
    archive = ROOT / "extractor.zip"
    if LOCAL_FIXTURE:
        source = Path(os.environ["RUNNER_TEMP"]) / "battle-ex-meteor-rcm-verified.exe"
        if source.is_symlink() or not source.is_file() or source.stat().st_size != SIZE or digest(source) != PACKAGE_SHA:
            raise RuntimeError("missing or changed verified Runner-local fixture")
        with source.open("rb") as src, package.open("xb") as dst:
            shutil.copyfileobj(src, dst, 1024 * 1024)
        if digest(package) != PACKAGE_SHA:
            raise RuntimeError("local fixture copy digest mismatch")
        source.unlink()
    else:
        for attempt in range(2):
            try:
                h = hashlib.sha256(); count = 0
                with request("/package") as r, package.open("wb") as f:
                    if r.status != 200 or (r.headers.get("Content-Length") != str(SIZE) and not (PRIVATE_URL and r.headers.get("Content-Length") is None)):
                        raise RuntimeError("unexpected package response")
                    while True:
                        part = r.read(1024*1024)
                        if not part: break
                        count += len(part)
                        if count > SIZE: raise RuntimeError("package exceeded size limit")
                        h.update(part); f.write(part)
                if count != SIZE or h.hexdigest()!=PACKAGE_SHA:
                    raise RuntimeError("candidate integrity check failed")
                break
            except RuntimeError: raise
            except urllib.error.HTTPError as e:
                package.unlink(missing_ok=True)
                status=e.code
                e.close()
                # Do not retry access denials, expired/missing objects, or provider
                # rate limits. Report only the code, never a bearer URL or body.
                if status not in (408,425,500,502,503,504) or attempt:
                    raise RuntimeError("private package transfer HTTP "+str(status)) from None
                print("retrying private transfer after HTTP "+str(status),flush=True)
                time.sleep(2)
            except Exception as e:
                package.unlink(missing_ok=True)
                if attempt: raise RuntimeError("private package transfer unavailable: "+type(e).__name__) from None
                print("retrying private transfer after "+type(e).__name__, flush=True)
                time.sleep(2)
    print("PASS: exact private candidate bytes verified", flush=True)
    spec = importlib.util.spec_from_file_location("verified_download", Path(__file__).with_name("install-ci-ra1.py"))
    module = importlib.util.module_from_spec(spec); spec.loader.exec_module(module)
    module.download(EXTRACTOR, archive)
    exe = ROOT / "innoextract.exe"
    with zipfile.ZipFile(archive) as z:
        data = z.read("innoextract.exe")
        if len(data)>4*1024*1024: raise RuntimeError("unexpected extractor")
        exe.write_bytes(data)
    env = {k:v for k,v in os.environ.items()
           if not k.upper().startswith(("BATTLE_","BEX_","GITHUB_","ACTIONS_","RUNNER_"))
           and k.upper() not in ("GH_TOKEN","GITHUB_TOKEN")}
    subprocess.run([str(exe),"--extract","--test","--language","chinesesimp","--no-extract-unknown",
                    "--output-dir",str(ROOT/"unpacked"),str(package)],cwd=ROOT,env=env,
                   timeout=180,check=True,stdout=subprocess.DEVNULL)
    game = ROOT/"unpacked/app"
    for name, expected in FILES.items():
        if digest(game/name)!=expected: raise RuntimeError("unexpected selected game file: "+name)
    print("PASS: extracted enhanced Meteor.exe, renderer and configuration",flush=True)
    # Do not rely on Windows collision suffix naming or separators.
    earlier_sha = "289afb0aa44a47921d167fc24d6d404c60d6d00c299ac27d45fc61e16231b498"
    comparison = {"schema":"battle-ex.meteor-archive-comparison.v1",
                  "enhancedVerified":True,"earlierVerified":False,"attempts":[]}
    collision=ROOT/"collision"
    try:
        for mode, extra in (("basename-filter",["--include","Meteor.exe"]),("full-collision",[])):
            shutil.rmtree(collision,ignore_errors=True)
            try:
                # Initial full extraction already tested archive integrity.
                subprocess.run([str(exe),"--extract","--language","chinesesimp",
                                "--collisions","rename","--no-extract-unknown",
                                *extra,"--output-dir",str(collision),str(package)],
                               cwd=ROOT,env=env,timeout=180,check=True,stdout=subprocess.DEVNULL)
                candidates=[]
                app=collision/"app"
                if app.is_dir():
                    for p in app.iterdir():
                        if not p.is_file() or not p.name.lower().startswith("meteor"):
                            continue
                        if p.stat().st_size > 8*1024*1024:
                            continue
                        sha=digest(p)
                        if sha in (earlier_sha,FILES["Meteor.exe"]):
                            candidates.append((p,sha))
                earlier=next((p for p,sha in candidates if sha==earlier_sha),None)
                final=any(sha==FILES["Meteor.exe"] for _,sha in candidates)
                comparison["attempts"].append({"mode":mode,"verifiedEntries":len(candidates),
                                               "earlierFound":earlier is not None,"enhancedFound":final})
                print("Archive comparison "+mode+": verified entries="+str(len(candidates)),flush=True)
                if earlier is not None and final:
                    alt=ROOT/"earlier/app"
                    shutil.copytree(game,alt)
                    shutil.copyfile(earlier,alt/"Meteor.exe")
                    if digest(alt/"Meteor.exe")!=earlier_sha:
                        raise RuntimeError("earlier copied executable digest mismatch")
                    comparison["earlierVerified"]=True
                    print("PASS: verified both exact archive entries; separate data directories",flush=True)
                    break
            except (OSError,subprocess.SubprocessError,RuntimeError) as error:
                comparison["attempts"].append({"mode":mode,"errorType":type(error).__name__})
                shutil.rmtree(ROOT/"earlier",ignore_errors=True)
    finally:
        shutil.rmtree(collision,ignore_errors=True)
        if not comparison["earlierVerified"]:
            shutil.rmtree(ROOT/"earlier",ignore_errors=True)
            print("OPEN: earlier archive comparison not available; enhanced diagnostic will still run",flush=True)
        (ROOT/"archive-comparison.json").write_text(json.dumps(comparison,indent=2),encoding="utf-8")
    package.unlink(); archive.unlink(); exe.unlink()

def screen():
    # Same runner, two private evidence slots. a=enhanced, b=earlier.
    for variant, role in (("enhanced","a"),("earlier","b")):
        path=ROOT/("window-"+variant+".png")
        if not path.is_file():
            print("No foreground window image for "+variant);continue
        if path.stat().st_size > 4*1024*1024:
            raise RuntimeError("private image limit exceeded")
        with request("/screen",data=path.read_bytes(),content_type="image/png",role=role) as r:
            if r.status!=201: raise RuntimeError("private evidence upload failed")
        path.unlink()
        print("PASS: private "+variant+" window evidence returned")

if __name__=="__main__":
    try:
        if sys.argv[1]=="prepare": prepare()
        elif sys.argv[1]=="screen": screen()
        else: raise RuntimeError("unknown operation")
    except Exception as e:
        # Never print redirect URLs, bearer tokens or remote request bodies.
        print("OPEN: "+type(e).__name__+((": "+str(e)) if type(e) is RuntimeError else ""),file=sys.stderr)
        sys.exit(1)
