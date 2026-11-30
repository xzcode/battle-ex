#!/usr/bin/env python3
"""CI-only, per-run Linux coordinator. No production service or credentials."""
import base64
import hashlib
import hmac
import http.server
import json
import os
import pathlib
import re
import secrets
import signal
import ssl
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request


ROOT = pathlib.Path(__file__).resolve().parents[1]
OUT = ROOT / "artifacts" / "dual-coordinator"
OUT.mkdir(parents=True, exist_ok=True)
ROLES = ("a", "b")
REPO = "xzcode/battle-ex"
PHASES = ("ready", "traffic", "discovery", "left")
assert os.environ.get("GITHUB_ACTIONS") == "true" and os.environ.get("RUNNER_OS") == "Linux"
assert os.environ.get("GITHUB_REPOSITORY") == REPO and os.environ.get("GITHUB_REF") == "refs/heads/master"
run_id, attempt, sha = (os.environ[n] for n in ("GITHUB_RUN_ID", "GITHUB_RUN_ATTEMPT", "GITHUB_SHA"))
assert re.fullmatch(r"\d+", run_id) and re.fullmatch(r"\d+", attempt) and re.fullmatch(r"[a-f0-9]{40}", sha)
lock = threading.Lock()
accounts, barriers, results = {}, {}, {}
failed_peers = set()
fixture_room = None
nonce = secrets.token_hex(16)
processes, logs = [], []
server = None
stopped = threading.Event()

def checked(*args, **kwargs):
    return subprocess.run([str(x) for x in args], check=True, **kwargs)

def launch(name, args, env=None):
    log = (OUT / (name + ".log")).open("wb")
    logs.append(log)
    child_env = {k:v for k,v in (env if env is not None else os.environ).items()
                 if k not in ("GH_TOKEN", "GITHUB_TOKEN") and not k.startswith("ACTIONS_")}
    child = subprocess.Popen([str(x) for x in args], env=child_env, stdout=log, stderr=subprocess.STDOUT)
    processes.append(child)
    return child

def stop_child(child):
    if child.poll() is None:
        child.terminate()
        try:
            child.wait(timeout=6)
        except subprocess.TimeoutExpired:
            child.kill()
            child.wait()

def wait_for(desc, timeout, check):
    end = time.monotonic() + timeout
    while time.monotonic() < end and not stopped.is_set():
        if any(p.poll() is not None for p in processes):
            raise RuntimeError("fixture subprocess exited while waiting for " + desc)
        value = check()
        if value:
            return value
        time.sleep(1)
    raise RuntimeError("timeout: " + desc)

def http_json(origin, path, method="GET", body=None, token=None, context=None, want=200):
    headers = {}
    if token:
        headers["Authorization"] = "Bearer " + token
    data = None if body is None else json.dumps(body).encode()
    if data is not None:
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(origin + path, data=data, headers=headers, method=method)
    with urllib.request.urlopen(req, context=context, timeout=8) as response:
        if response.status != want:
            raise RuntimeError("unexpected fixture HTTP status")
        raw = response.read(1048576)
        return json.loads(raw) if raw else None

def health_document():
    return {"run": run_id, "attempt": attempt, "sha": sha}

class TunnelProbe(http.server.BaseHTTPRequestHandler):
    """Before starting the authority, expose only a harmless readiness document."""
    def log_message(self, *args):
        pass

    def do_GET(self):
        if self.path != "/ci/health":
            self.send_error(404)
            return
        raw = json.dumps(health_document()).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

def tunnel_diagnostic(name, child, error):
    # Quick-tunnel logs are not application/API logs. Remove the public
    # hostname before retaining a bounded diagnostic tail. No credentials
    # are passed to cloudflared, and only the tunnel startup log is read.
    path = OUT / (name + ".log")
    raw = path.read_text(errors="replace") if path.exists() else ""
    tail = re.sub(r"https://[a-z0-9-]+\.trycloudflare\.com", "<temporary-url>", raw)
    with (OUT/"tunnel-diagnostics.log").open("a", encoding="utf-8") as out:
        out.write(f"{name}: exit={child.poll()} {type(error).__name__}: {error}\n")
        out.write("\n".join(tail.splitlines()[-24:])+"\n")

def start_public_tunnel():
    # Check actual HTTPS reachability, not just the provider announcing a
    # hostname. Retry only BEFORE credentials/manifest are published;
    # never silently switch a live fixture's signed relay origin.
    probe = http.server.ThreadingHTTPServer(("127.0.0.1", 18080), TunnelProbe)
    thread = threading.Thread(target=probe.serve_forever, daemon=True)
    thread.start()
    try:
        for index in range(1, 4):
            if stopped.is_set():
                raise RuntimeError("fixture stopped")
            name = f"tunnel-attempt-{index}"
            cloud = launch(name, [ROOT/"ci-bin/cloudflared", "tunnel", "--no-autoupdate",
                        "--protocol", "http2", "--url", "http://127.0.0.1:18080"])
            def endpoint():
                raw = (OUT/(name+".log")).read_text(errors="replace")
                match = re.search(r"https://[a-z0-9-]+\.trycloudflare\.com", raw)
                if not match:
                    return None
                url = match.group(0)
                try:
                    return url if http_json(url,"/ci/health") == health_document() else None
                except (OSError, urllib.error.URLError, ValueError):
                    return None
            try:
                public = wait_for("reachable temporary HTTPS endpoint", 100, endpoint)
                print(f"PASS: temporary HTTPS tunnel reachable (attempt {index})", flush=True)
                return public
            except RuntimeError as error:
                tunnel_diagnostic(name, cloud, error)
                stop_child(cloud)
                processes.remove(cloud)
                print(f"Temporary tunnel attempt {index} failed; retry before publishing manifest", flush=True)
                if index < 3:
                    stopped.wait(index*3)
        raise RuntimeError("temporary tunnel unavailable after three bounded attempts")
    finally:
        probe.shutdown()
        probe.server_close()
        thread.join(timeout=3)

def peer_public_keys(d):
    """Only public keys from the same workflow run/attempt; no private
    credentials or GitHub identity tokens leave the runner."""
    peers = {}
    for role in ROLES:
        target = d / ("peer-"+role)
        target.mkdir()
        def download():
            r = subprocess.run(["gh","run","download",run_id,"-R",REPO,
                "-n",f"dual-peer-key-{role}-{attempt}","-D",str(target)],
                stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=30)
            return r.returncode == 0 and (target/"public.pem").is_file() and (target/"peer.json").is_file()
        wait_for("public key from runner "+role,420,download)
        meta = json.loads((target/"peer.json").read_text())
        if (meta["run"],meta["attempt"],meta["sha"],meta["role"]) != (run_id,attempt,sha,role):
            raise ValueError("wrong peer artifact identity")
        if not re.fullmatch(r"[a-f0-9]{64}",meta["machine"]):
            raise ValueError("invalid peer identity")
        pem = target/"public.pem"
        if pem.stat().st_size > 8192:
            raise ValueError("invalid public key size")
        desc = checked("openssl","pkey","-pubin","-in",pem,"-text","-noout",capture_output=True,text=True).stdout
        if "Public-Key: (3072 bit)" not in desc:
            raise ValueError("expected ephemeral 3072-bit RSA key")
        peers[role] = (pem,meta["machine"])
    if peers["a"][1] == peers["b"][1] or peers["a"][0].read_bytes() == peers["b"][0].read_bytes():
        raise ValueError("two distinct peer machines and keys required")
    return peers

def envelope(pub, value):
    raw = json.dumps(value,separators=(",",":")).encode()
    encrypted = checked("openssl","pkeyutl","-encrypt","-pubin","-inkey",pub,
        "-pkeyopt","rsa_padding_mode:oaep","-pkeyopt","rsa_oaep_md:sha256",
        "-pkeyopt","rsa_mgf1_md:sha256",input=raw,capture_output=True).stdout
    if len(encrypted) != 384:
        raise ValueError("invalid encrypted envelope")
    return base64.b64encode(encrypted).decode("ascii")

class Control(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass  # Never log bearer tokens, bodies or signed URLs.

    def send_json(self, status, value):
        raw = json.dumps(value).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        if self.path == "/ci/health":
            self.send_json(200, {"run": run_id, "attempt": attempt, "sha": sha})
        else:
            self.send_json(404, {})

    def do_POST(self):
        try:
            size = int(self.headers.get("Content-Length", "0"))
            if not 0 < size <= 4096:
                return self.send_json(400, {})
            body = json.loads(self.rfile.read(size))
            role = body.get("role")
            header = self.headers.get("Authorization", "")
            if role not in ROLES or not header.startswith("Bearer "):
                return self.send_json(403, {})
            token = header[7:]
            if not hmac.compare_digest(token, accounts[role]["token"]):
                return self.send_json(403, {})
            with lock:
                if self.path == "/ci/barrier":
                    phase = body.get("phase")
                    if phase not in PHASES:
                        return self.send_json(400, {})
                    if phase != PHASES[0] and role not in barriers.get(PHASES[PHASES.index(phase)-1], set()):
                        return self.send_json(409, {})
                    reached = barriers.setdefault(phase, set())
                    reached.add(role)
                    return self.send_json(200, {"ready": reached == set(ROLES),
                                                "failed": bool(failed_peers)})
                if self.path == "/ci/result":
                    if body.get("ok") is False:
                        failed_peers.add(role)
                        return self.send_json(200, {"recorded": True})
                    if body.get("ok") is not True or role not in barriers.get("left", set()):
                        return self.send_json(409, {})
                    # Store only boolean evidence and count; no caller-controlled text.
                    report = body.get("evidence")
                    if not isinstance(report, dict):
                        return self.send_json(400, {})
                    keys = ("tcp", "udp", "nativeAdapter", "relay", "cleanup")
                    if any(report.get(k) is not True for k in keys) or not isinstance(report.get("discoveryReceived"), bool):
                        return self.send_json(400, {})
                    results[role] = {k: report[k] for k in keys + ("discoveryReceived",)}
                    return self.send_json(200, {"recorded": True})
            self.send_json(404, {})
        except (ValueError, KeyError, TypeError, OSError):
            self.send_json(403, {})

def on_stop(*_):
    stopped.set()

def main():
    global server, fixture_room
    signal.signal(signal.SIGTERM, on_stop)
    signal.signal(signal.SIGINT, on_stop)
    with tempfile.TemporaryDirectory(prefix="battle-dual-") as temp:
        d = pathlib.Path(temp)
        peers = peer_public_keys(d)
        cert, key, p12 = d/"tls.crt", d/"tls.key", d/"tls.p12"
        passwd = secrets.token_hex(24)
        env = dict(os.environ, BATTLE_TEST_P12_PASSWORD=passwd)
        checked("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                "-subj", "/CN=Battle EX ephemeral CI", "-addext", "subjectAltName=IP:127.0.0.1",
                "-addext", "extendedKeyUsage=serverAuth", "-keyout", key, "-out", cert,
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        checked("openssl", "pkcs12", "-export", "-in", cert, "-inkey", key, "-out", p12,
                "-passout", "env:BATTLE_TEST_P12_PASSWORD", env=env,
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        issuer_file, relay_secret = d/"issuer.key", d/"relay.secret"
        relay_bin = ROOT/"agent/bin/battle-relay"
        issuer = checked(relay_bin, "keygen", "-out", issuer_file, capture_output=True, text=True).stdout.strip()
        assert re.fullmatch(r"[a-f0-9]{64}", issuer)
        relay_secret.write_text(secrets.token_hex(32)+"\n")
        os.chmod(relay_secret, 0o600)
        public = start_public_tunnel()
        local_api = "https://127.0.0.1:18441"
        local_relay = "https://127.0.0.1:18442"
        tls = ssl.create_default_context(cafile=str(cert))
        launch("server", ["java", "-jar", ROOT/"server/target/battle-ex-server-0.1.0-SNAPSHOT.jar"],
            dict(env, JAVA_TOOL_OPTIONS="-Xms64m -Xmx384m -XX:ActiveProcessorCount=2",
                 BATTLE_BIND="127.0.0.1", BATTLE_PORT="18441", BATTLE_STATE_MODE="memory", BATTLE_MONGO_URI="",
                 BATTLE_NETWORK_ISSUER_KEY_FILE=str(issuer_file), BATTLE_NETWORK_RELAY_SECRET_FILE=str(relay_secret),
                 BATTLE_NETWORK_RELAY_URL=public.replace("https://","wss://")+"/relay/v1",
                 BATTLE_NETWORK_ICE="false", BATTLE_NETWORK_GAME_DISCOVERY="true",
                 BATTLE_NETWORK_RELAY_DIRECTORY_FILE="", BATTLE_NETWORK_LEASE_SECONDS="840",
                 BATTLE_COMPETITION_RESULT_ISSUER="", BATTLE_COMPETITION_RANKED_GAMES="",
                 BATTLE_MODERATION_KEY_SHA256="", BATTLE_OPERATIONS_ROOT_USERS="",
                 SERVER_SSL_ENABLED="true", SERVER_SSL_KEY_STORE=str(p12),
                 SERVER_SSL_KEY_STORE_TYPE="PKCS12", SERVER_SSL_KEY_STORE_PASSWORD=passwd))
        def api_ready():
            try:
                http_json(local_api,"/api/v1/lobby",context=tls)
            except urllib.error.HTTPError as exc:
                return exc.code == 401
            except (OSError, urllib.error.URLError):
                return False
            return False
        wait_for("private API", 90, api_ready)
        for role in ROLES:
            accounts[role] = http_json(local_api,"/api/v1/register","POST",
                {"username":"dual_"+role+"_"+secrets.token_hex(5),"password":secrets.token_hex(24)},
                context=tls,want=201)
        a,b = (accounts[role]["token"] for role in ROLES)
        room = http_json(local_api,"/api/v1/rooms","POST",
            {"name":"Dual Windows CI","gameId":"warcraft3","capacity":2,"visibility":"PRIVATE"},
            a,tls,201)
        fixture_room = room["id"]
        invite = http_json(local_api,f"/api/v1/rooms/{fixture_room}/invitation",token=a,context=tls)
        http_json(local_api,f"/api/v1/rooms/{fixture_room}/join","POST",invite,b,tls)
        launch("relay", [relay_bin,"--listen","127.0.0.1:18442","--issuer",issuer,
            "--secret-file",relay_secret,"--authority",local_api,"--authority-ca",cert,"--cert",cert,"--key",key])
        server = http.server.ThreadingHTTPServer(("127.0.0.1",18443),Control)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        launch("proxy", [ROOT/"ci-bin/dual-proxy","-api",local_api,"-relay",local_relay,
            "-control","http://127.0.0.1:18443","-ca",cert,"-room",fixture_room])
        def reachable():
            try:
                return http_json(public,"/ci/health") == {"run":run_id,"attempt":attempt,"sha":sha}
            except (OSError,urllib.error.URLError,ValueError):
                return False
        wait_for("external HTTPS health",90,reachable)
        # Check that untrusted clients cannot register or obtain test accounts.
        for path in ("/api/v1/register","/api/v1/login","/api/v1/network/relay/authorize","/ci/bootstrap"):
            try:
                http_json(public,path,"POST",{})
                raise RuntimeError("forbidden public route unexpectedly available")
            except urllib.error.HTTPError as exc:
                if exc.code != 404:
                    raise
        # Test credentials are encrypted to each peer's local private key.
        # The public workflow artifact contains no plaintext bearer tokens.
        encrypted = {}
        for role in ROLES:
            account, peer = accounts[role], accounts["b" if role == "a" else "a"]
            encrypted[role] = envelope(peers[role][0], {"token":account["token"],
                "userId":account["user"]["id"],"peerId":peer["user"]["id"],
                "roomId":fixture_room,"nonce":nonce})
        manifest = {"origin":public,"issuer":issuer,"run":run_id,"attempt":attempt,"sha":sha,
                    "encrypted":encrypted}
        (OUT/"endpoint.json.tmp").write_text(json.dumps(manifest))
        (OUT/"endpoint.json.tmp").replace(OUT/"endpoint.json")
        print("PASS: temporary HTTPS, isolated accounts, closed registration and encrypted per-runner credentials",flush=True)
        def both():
            with lock:
                return set(results) == set(ROLES) or bool(failed_peers)
        wait_for("both independent Windows peers", 780, both)
        with lock:
            evidence = {"run":run_id,"attempt":attempt,"sha":sha,"peers":dict(results),
                        "failedPeers":sorted(failed_peers),
                        "distinctRunnerIdentities":True,"forcedRelay":True}
        (OUT/"result.json").write_text(json.dumps(evidence,indent=2)+"\n")
        if evidence["failedPeers"]:
            raise RuntimeError("native peer failure reported: "+", ".join(evidence["failedPeers"]))
        print("PASS: two independent authenticated Windows jobs completed native TCP/UDP and cleanup",flush=True)

if __name__ == "__main__":
    code = 1
    try:
        main()
        code = 0
    finally:
        if server:
            server.shutdown()
            server.server_close()
        for p in reversed(processes):
            stop_child(p)
        for log in logs:
            log.close()
        (OUT/"exit-code.txt").write_text(str(code)+"\n")
    sys.exit(code)
