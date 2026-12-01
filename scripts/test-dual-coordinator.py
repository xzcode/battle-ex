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
MODE = os.environ.get("BATTLE_DUAL_MODE", "relay")
assert MODE in ("relay", "ice", "game", "game-ice", "hlds", "ra1")
GAME_MODE = MODE in ("game", "game-ice")
ICE_MODE = MODE in ("ice", "game-ice")
HLDS_MODE = MODE == "hlds"
RA1_MODE = MODE == "ra1"
RA1_ENGINE = "28babe3f366d1919a5394804b4100f8ac67d0b6028a1112401c348e7f018c8a4"
RA1_MAP = "905b9fd1b4a114df887204dbe5a473a8ef472d8e7a4519ba34c246360769b9ff"
RA1_ROUNDS = 3
RA1_INTERVAL = 20
RA1_PHASES = ("ra1-ready", "ra1-playing") + tuple(f"ra1-round-{i}" for i in range(1, RA1_ROUNDS+1)) + ("ra1-finished",)
HLDS_ROUNDS = 3
HLDS_PHASES = ("hlds-port-ready", "hlds-port-echo", "hlds-ready") + tuple(f"hlds-query-{i}" for i in range(1, HLDS_ROUNDS + 1)) + ("hlds-local-diagnostic",)
ICE_PHASES = ("ice-ready", "ice-proven", "relay-restored")
GAME_START = ("game-ready", "game-joined", "game-message")
SOAK_ROUNDS = 4
SOAK_INTERVAL = 30
SOAK_PHASES = tuple(f"game-soak-{i}" for i in range(1, SOAK_ROUNDS + 1))
GAME_PHASES = GAME_START + ("game-synced",)
GAME_ICE_PHASES = GAME_START + ("ice-ready", "game-direct-ready", "game-direct-message", "ice-proven",
    "relay-restored", "game-fallback-ready", "game-fallback") + SOAK_PHASES + ("game-synced",)
PHASES = ("ready", "traffic") + (
    GAME_ICE_PHASES if MODE == "game-ice" else ICE_PHASES if MODE == "ice"
    else GAME_PHASES if MODE == "game" else HLDS_PHASES if HLDS_MODE else RA1_PHASES if RA1_MODE else ()) + ("discovery", "left")
GAME_COMMIT = "5d682733e482950f686663c129adc4b751c8d790"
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
ice_gate = None
game_soak = None
ra1_times = {}
process_lock = threading.Lock()
stopped = threading.Event()

def checked(*args, **kwargs):
    return subprocess.run([str(x) for x in args], check=True, **kwargs)

def launch(name, args, env=None):
    log = (OUT / (name + ".log")).open("wb")
    logs.append(log)
    child_env = {k:v for k,v in (env if env is not None else os.environ).items()
                 if k not in ("GH_TOKEN", "GITHUB_TOKEN") and not k.startswith("ACTIONS_")}
    child = subprocess.Popen([str(x) for x in args], env=child_env, stdout=log, stderr=subprocess.STDOUT)
    with process_lock:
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

def stop_fixture_process(child):
    # Remove intentionally stopped children from liveness checks first.
    with process_lock:
        processes.remove(child)
    stop_child(child)

def wait_for(desc, timeout, check):
    end = time.monotonic() + timeout
    while time.monotonic() < end and not stopped.is_set():
        with process_lock:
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
    return {"run": run_id, "attempt": attempt, "sha": sha, "mode": MODE}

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
                stop_fixture_process(cloud)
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
                "-n",f"dual-peer-key-{MODE}-{role}-{attempt}","-D",str(target)],
                stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=30)
            return r.returncode == 0 and (target/"public.pem").is_file() and (target/"peer.json").is_file()
        def download_or_failed():
            if (HLDS_MODE and role == "a") or RA1_MODE:
                marker = target / "unavailable"
                marker.mkdir(exist_ok=True)
                failed = subprocess.run(["gh","run","download",run_id,"-R",REPO,
                    "-n",f"dual-peer-unavailable-{MODE}-{role}-{attempt}","-D",str(marker)],
                    stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=30)
                if failed.returncode == 0 and (marker/"setup-unavailable.txt").is_file():
                    raise RuntimeError("official game fixture installation failed for "+role)
            return download()
        wait_for("public key from runner "+role,1080 if HLDS_MODE else 900 if GAME_MODE or RA1_MODE else 420,download_or_failed)
        meta = json.loads((target/"peer.json").read_text())
        if (meta["run"],meta["attempt"],meta["sha"],meta["mode"],meta["role"]) != (run_id,attempt,sha,MODE,role):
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

class IceGate:
    """Coordinate a real data-plane outage, leaving signaling intact.

    Called under the coordinator lock. Only the two authenticated fixture
    roles may vote; the coordinator owns process lifecycle and evidence.
    """
    def __init__(self, pause_data, resume_data, stop_signal):
        self.pause_data, self.resume_data, self.stop_signal = pause_data, resume_data, stop_signal
        self.selected, self.direct = {}, {}
        self.paused = False
        self.paused_ever = False
        self.signal_stopped = False
        self.selection_decided = False

    @staticmethod
    def vote(votes, role, value):
        if type(value) is not bool or (role in votes and votes[role] != value):
            raise ValueError("invalid or changed phase evidence")
        votes[role] = value

    def phase(self, phase, role, body, reached):
        if phase == "ice-ready":
            self.vote(self.selected, role, body.get("selected"))
            if reached == set(ROLES) and not self.selection_decided:
                if all(self.selected.values()):
                    self.pause_data()
                    self.paused = self.paused_ever = True
                self.selection_decided = True
        elif phase == "ice-proven":
            direct = body.get("direct")
            if direct is True and not self.paused_ever:
                raise ValueError("direct claim without stopped data relay")
            self.vote(self.direct, role, direct)
            if reached == set(ROLES) and self.paused:
                self.resume_data()
                self.paused = False
        elif phase == "relay-restored" and reached == set(ROLES) and not self.signal_stopped:
            # The restored data relay is already connected on both peers.
            # Stop the independent signaling backend to invalidate ICE and
            # require subsequent application traffic to use relay fallback.
            self.stop_signal()
            self.signal_stopped = True
        return {"relayPaused": self.paused, "signalStopped": self.signal_stopped}

    def verified(self):
        return self.paused_ever and set(self.direct) == set(ROLES) and all(self.direct.values())

class GameSoakGate:
    """Coordinator monotonic-clock proof, only after both game peers attest
    each fresh message. Repeated barrier polls cannot shorten the interval."""
    def __init__(self, clock=time.monotonic):
        self.clock = clock
        self.start = None
        self.last = None
        self.intervals = []

    def phase(self, phase, reached):
        if reached != set(ROLES):
            return
        if phase == "game-fallback":
            if self.start is None:
                self.start = self.last = self.clock()
        elif phase in SOAK_PHASES:
            index = SOAK_PHASES.index(phase)
            if index < len(self.intervals):
                return
            now = self.clock()
            if self.last is None or index != len(self.intervals) or now - self.last < SOAK_INTERVAL:
                raise RuntimeError("game soak round too early or out of order")
            self.intervals.append(now - self.last)
            self.last = now

    def verified(self):
        return len(self.intervals) == SOAK_ROUNDS and all(x >= SOAK_INTERVAL for x in self.intervals)

    def seconds(self):
        return sum(self.intervals)

def valid_hlds_report(role, report):
    # Host process/listener proof and actual remote query proof are
    # distinct requirements. Local self-query is an explicit diagnostic.
    count = report.get("hldsQueries")
    protocol = report.get("hldsProtocol")
    if (role not in ROLES or type(count) is not int or type(protocol) is not int
            or not 0 <= count <= HLDS_ROUNDS
            or report.get("hldsServer") is not (role == "a")
            or report.get("hldsListener") is not (role == "a")
            or report.get("hldsPortEcho") is not True
            or report.get("hldsPlayerList") is not (count > 0)
            or report.get("hldsClientGameplay") is not False
            or report.get("discoveryReceived") is not False):
        return False
    if role == "a":
        if any(type(report.get(k)) is not bool for k in ("hldsLocalUDP","hldsLoopbackA2S","hldsPostMap")):
            return False
    elif count != HLDS_ROUNDS or any(k not in report or report[k] is not None for k in ("hldsLocalUDP","hldsLoopbackA2S","hldsPostMap")):
        return False
    if count == 0:
        return (protocol == 0 and report.get("hldsMap") == ""
                and report.get("hldsFolder") == "")
    return (1 <= protocol <= 255 and report.get("hldsMap") == "de_dust2"
            and report.get("hldsFolder") == "cstrike")

def hlds_acceptance(reports):
    host, remote = reports.get("a", {}), reports.get("b", {})
    return {"hldsRemoteVerified": valid_hlds_report("a", host) and valid_hlds_report("b", remote),
            "hldsLocalVerified": valid_hlds_report("a", host) and host["hldsQueries"] == HLDS_ROUNDS,
            "hldsLocalUDP": host.get("hldsLocalUDP"),
            "hldsPortEcho": host.get("hldsPortEcho") is True and remote.get("hldsPortEcho") is True,
            "hldsLoopbackA2S": host.get("hldsLoopbackA2S"),
            "hldsPostMap": host.get("hldsPostMap"),
            "hldsClientGameplay": False}

def valid_ra1_report(report):
    return (report.get("ra1Engine") == RA1_ENGINE
            and report.get("ra1Map") == RA1_MAP
            and type(report.get("ra1Rounds")) is int and report["ra1Rounds"] == RA1_ROUNDS
            and type(report.get("ra1ReplayGrowth")) is int and report["ra1ReplayGrowth"] >= 256*RA1_ROUNDS
            and type(report.get("ra1Tx")) is int and report["ra1Tx"] >= 2048*RA1_ROUNDS
            and type(report.get("ra1Rx")) is int and report["ra1Rx"] >= 2048*RA1_ROUNDS
            and type(report.get("ra1Seconds")) in (float,int) and 60 <= report["ra1Seconds"] <= 660
            and report.get("ra1Stopped") is True and report.get("discoveryReceived") is False)

def ra1_record_phase(phase, reached, now):
    if reached != set(ROLES) or phase not in RA1_PHASES or phase in ra1_times:
        return
    if phase.startswith("ra1-round-"):
        i = int(phase.rsplit("-",1)[1])
        previous = "ra1-playing" if i == 1 else f"ra1-round-{i-1}"
        if previous not in ra1_times or now-ra1_times[previous] < RA1_INTERVAL:
            raise RuntimeError("RA1 timed game phase too early")
    ra1_times[phase] = now

def ra1_verified():
    return all(phase in ra1_times for phase in RA1_PHASES) and ra1_times["ra1-round-3"]-ra1_times["ra1-playing"] >= 60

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
            self.send_json(200, health_document())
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
                    # A failed peer must not trigger subsequent fixture
                    # process transitions or leave the other waiting.
                    if failed_peers:
                        return self.send_json(200, {"ready": False, "failed": True})
                    if phase != PHASES[0] and barriers.get(PHASES[PHASES.index(phase)-1], set()) != set(ROLES):
                        return self.send_json(409, {})
                    reached = barriers.setdefault(phase, set()) | {role}
                    state = {}
                    try:
                        if ICE_MODE and phase in ICE_PHASES:
                            state = ice_gate.phase(phase, role, body, reached)
                        if MODE == "game-ice":
                            game_soak.phase(phase, reached)
                        if RA1_MODE:
                            ra1_record_phase(phase, reached, time.monotonic())
                    except RuntimeError:
                        failed_peers.add(role)
                        return self.send_json(200, {"ready": False, "failed": True})
                    barriers[phase] = reached
                    return self.send_json(200, {"ready": reached == set(ROLES),
                                                "failed": bool(failed_peers), **state})
                if self.path == "/ci/result":
                    if body.get("ok") is False:
                        failed_peers.add(role)
                        return self.send_json(200, {"recorded": True})
                    if failed_peers or body.get("ok") is not True or role not in barriers.get("left", set()):
                        return self.send_json(409, {})
                    # Store only boolean evidence and count; no caller-controlled text.
                    report = body.get("evidence")
                    if not isinstance(report, dict):
                        return self.send_json(400, {})
                    keys = ("tcp", "udp", "nativeAdapter", "relay", "cleanup")
                    if any(report.get(k) is not True for k in keys) or type(report.get("discoveryReceived")) is not bool:
                        return self.send_json(400, {})
                    extra = ()
                    if ICE_MODE:
                        if (type(report.get("directTraffic")) is not bool
                            or report["directTraffic"] != ice_gate.direct.get(role)
                            or report.get("fallbackTraffic") is not True
                            or not ice_gate.signal_stopped):
                            return self.send_json(400, {})
                        extra = ("directTraffic", "fallbackTraffic")
                    if GAME_MODE:
                        if report.get("gameCommit") != GAME_COMMIT or report.get("gameJoined") is not True or report.get("gameSynced") is not True:
                            return self.send_json(400, {})
                        extra += ("gameCommit", "gameJoined", "gameSynced")
                    if MODE == "game-ice":
                        if (report.get("directTraffic") is not True or report.get("gameContinuous") is not True
                            or type(report.get("gameMessages")) is not int or report["gameMessages"] != 3 + SOAK_ROUNDS
                            or not game_soak.verified() or not ice_gate.verified()):
                            return self.send_json(400, {})
                        extra += ("gameContinuous", "gameMessages")
                    if HLDS_MODE:
                        if not valid_hlds_report(role, report):
                            return self.send_json(400, {})
                        extra += ("hldsMap", "hldsFolder", "hldsQueries", "hldsProtocol",
                                  "hldsServer", "hldsListener", "hldsLocalUDP", "hldsPortEcho",
                                  "hldsLoopbackA2S", "hldsPostMap", "hldsPlayerList", "hldsClientGameplay")
                    if RA1_MODE:
                        if not valid_ra1_report(report) or not ra1_verified():
                            return self.send_json(400, {})
                        extra += ("ra1Engine","ra1Map","ra1Rounds","ra1ReplayGrowth","ra1Tx","ra1Rx","ra1Seconds","ra1Stopped")
                    results[role] = {k: report[k] for k in keys + ("discoveryReceived",) + extra}
                    return self.send_json(200, {"recorded": True})
            self.send_json(404, {})
        except (ValueError, KeyError, TypeError, OSError):
            self.send_json(403, {})

def on_stop(*_):
    stopped.set()

def main():
    global server, fixture_room, ice_gate, game_soak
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
                 BATTLE_NETWORK_ICE="true" if ICE_MODE else "false",
                 BATTLE_NETWORK_STUN_URL="stun:stun.cloudflare.com:3478" if ICE_MODE else "",
                 BATTLE_NETWORK_GAME_DISCOVERY="true",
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
            {"name":"Dual Windows CI","gameId":"cs16" if HLDS_MODE else "custom" if GAME_MODE or RA1_MODE else "warcraft3","capacity":2,"visibility":"PRIVATE"},
            a,tls,201)
        fixture_room = room["id"]
        invite = http_json(local_api,f"/api/v1/rooms/{fixture_room}/invitation",token=a,context=tls)
        http_json(local_api,f"/api/v1/rooms/{fixture_room}/join","POST",invite,b,tls)
        def relay_process(name, port):
            return launch(name, [relay_bin,"--listen",f"127.0.0.1:{port}","--issuer",issuer,
                "--secret-file",relay_secret,"--authority",local_api,"--authority-ca",cert,"--cert",cert,"--key",key])
        data_relay = relay_process("relay",18442)
        proxy_args = [ROOT/"ci-bin/dual-proxy","-api",local_api,"-relay",local_relay,
            "-control","http://127.0.0.1:18443","-ca",cert,"-room",fixture_room]
        if ICE_MODE:
            # Both backends use the real relay binary and identical signed
            # room authority. Only the appropriate route is exposed by the
            # proxy, allowing an actual data-only outage without killing ICE.
            signal_relay = relay_process("signal",18444)
            proxy_args.extend(["-signal","https://127.0.0.1:18444"])
            def pause_data():
                nonlocal data_relay
                stop_fixture_process(data_relay)
                if data_relay.poll() is None:
                    raise RuntimeError("data relay did not stop")
                print("ICE proof: WSS data relay stopped; signaling remains active",flush=True)
            def resume_data():
                nonlocal data_relay
                data_relay = relay_process("relay-restored",18442)
                print("ICE proof: WSS data relay restored",flush=True)
            def stop_signal():
                stop_fixture_process(signal_relay)
                if signal_relay.poll() is None:
                    raise RuntimeError("signaling relay did not stop")
                print("Fallback proof: ICE signaling stopped; WSS data relay remains active",flush=True)
            ice_gate = IceGate(pause_data, resume_data, stop_signal)
        if MODE == "game-ice":
            game_soak = GameSoakGate()
        server = http.server.ThreadingHTTPServer(("127.0.0.1",18443),Control)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        launch("proxy", proxy_args)
        def reachable():
            try:
                return http_json(public,"/ci/health") == health_document()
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
                    "mode":MODE,"encrypted":encrypted}
        (OUT/"endpoint.json.tmp").write_text(json.dumps(manifest))
        (OUT/"endpoint.json.tmp").replace(OUT/"endpoint.json")
        print("PASS: temporary HTTPS, isolated accounts, closed registration and encrypted per-runner credentials",flush=True)
        def both():
            with lock:
                return set(results) == set(ROLES) or bool(failed_peers)
        wait_for("both independent Windows peers", 780, both)
        # A failure is terminal, but give the remaining native peer a
        # bounded opportunity to receive failed=true, stop its game,
        # and report its own cleanup. Do not keep a failed fixture alive
        # for its full barrier timeout, or report it as successful.
        with lock:
            failed = bool(failed_peers)
        if failed:
            deadline = time.monotonic() + 18
            while time.monotonic() < deadline and not stopped.is_set():
                with lock:
                    if set(failed_peers) | set(results) == set(ROLES):
                        break
                time.sleep(0.25)
        with lock:
            evidence = {"run":run_id,"attempt":attempt,"sha":sha,"mode":MODE,"peers":dict(results),
                        "failedPeers":sorted(failed_peers),
                        "distinctRunnerIdentities":True,"forcedRelay":not ICE_MODE}
            if ICE_MODE:
                evidence.update({"iceSelected":dict(ice_gate.selected),
                                 "dataRelayStopped":ice_gate.paused_ever,
                                 "directVerified":ice_gate.verified(),
                                 "signalStopped":ice_gate.signal_stopped,
                                 "fallbackVerified":set(results) == set(ROLES) and
                                      all(r.get("fallbackTraffic") is True for r in results.values())})
            if MODE == "game-ice":
                evidence.update({"soakSeconds":round(game_soak.seconds(),3),
                                 "soakRounds":len(game_soak.intervals),
                                 "gameContinuityVerified":game_soak.verified() and set(results) == set(ROLES)
                                     and all(r.get("gameContinuous") is True for r in results.values())})
            if HLDS_MODE:
                evidence.update(hlds_acceptance(results))
            if RA1_MODE:
                evidence.update({"ra1MatchVerified":set(results)==set(ROLES) and ra1_verified(),
                                 "ra1ObservedSeconds":round(ra1_times["ra1-round-3"]-ra1_times["ra1-playing"],3) if ra1_verified() else None,
                                 "ra1LANBrowserTested":False,"ra1InteractiveInputTested":False})
        (OUT/"result.json").write_text(json.dumps(evidence,indent=2)+"\n")
        if evidence["failedPeers"]:
            raise RuntimeError("native peer failure reported: "+", ".join(evidence["failedPeers"]))
        print("PASS: two independent authenticated Windows jobs completed native TCP/UDP and cleanup",flush=True)
        if MODE == "game":
            print("PASS: pinned upstream Teeworlds native server/client joined and exchanged game messages through forced WSS relay",flush=True)
        if RA1_MODE:
            if not evidence["ra1MatchVerified"]:
                raise RuntimeError("RA1 game progress gate not proven")
            print(f'PASS: two original Red Alert 1 native engines advanced their recordings and bidirectional game traffic for {evidence["ra1ObservedSeconds"]:.1f}s over forced WSS; LAN browser and interactive input NOT RUN',flush=True)
        if HLDS_MODE:
            if not evidence["hldsRemoteVerified"]:
                raise RuntimeError("official HLDS remote query gate not proven")
            print("PASS: official CS 1.6 HLDS process/listener and three remote A2S_INFO/A2S_PLAYER rounds; full game client NOT RUN",flush=True)
            print(("PASS" if evidence["hldsLocalVerified"] else "OPEN")
                  + f': host-local A2S complete rounds {results["a"]["hldsQueries"]}/{HLDS_ROUNDS}; local UDP echo={evidence["hldsLocalUDP"]}',flush=True)
        if ICE_MODE:
            if not evidence["directVerified"] or not evidence["fallbackVerified"]:
                raise RuntimeError("ICE direct gate not proven; inspect result.json (fallback evidence retained)")
            print("PASS: direct traffic with WSS data relay stopped and actual WSS fallback after signaling loss",flush=True)
        if MODE == "game-ice":
            if not evidence["gameContinuityVerified"]:
                raise RuntimeError("game session continuity/soak not proven")
            print(f'PASS: same native Teeworlds session across direct-only and relay fallback; {evidence["soakRounds"]} fresh messages over {evidence["soakSeconds"]:.1f}s after fallback',flush=True)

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
