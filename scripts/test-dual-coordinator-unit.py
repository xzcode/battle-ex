#!/usr/bin/env python3
"""Test bootstrap retries without a public tunnel or real game accounts."""
import importlib.util
import os
import pathlib
import tempfile
import unittest
from unittest.mock import MagicMock, patch

HERE = pathlib.Path(__file__).resolve().parent
with patch.dict(os.environ, {
    "GITHUB_ACTIONS": "true", "RUNNER_OS": "Linux",
    "GITHUB_REPOSITORY": "xzcode/battle-ex", "GITHUB_REF": "refs/heads/master",
    "GITHUB_RUN_ID": "123", "GITHUB_RUN_ATTEMPT": "1", "GITHUB_SHA": "a" * 40,
    "BATTLE_DUAL_MODE": "relay",
}):
    spec = importlib.util.spec_from_file_location("coordinator", HERE / "test-dual-coordinator.py")
    coordinator = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(coordinator)

URL = "https://ci-test-example.trycloudflare.com"

class BootstrapTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.addCleanup(coordinator.processes.clear)
        self.addCleanup(coordinator.stopped.clear)
        coordinator.processes.clear()
        coordinator.stopped.clear()
        self.out = pathlib.Path(self.temp.name)
        self.children = []

    def fake_launch(self, name, args):
        child = MagicMock()
        child.poll.return_value = None
        self.children.append(child)
        coordinator.processes.append(child)
        (self.out / (name + ".log")).write_text("announced " + URL + "\n")
        return child

    def run_bootstrap(self, health):
        with patch.object(coordinator, "OUT", self.out), \
             patch.object(coordinator.http.server, "ThreadingHTTPServer") as server, \
             patch.object(coordinator, "launch", side_effect=self.fake_launch), \
             patch.object(coordinator, "http_json", side_effect=health), \
             patch.object(coordinator.stopped, "wait", return_value=False), \
             patch.object(coordinator, "wait_for") as wait:
            def check_once(desc, timeout, check):
                value = check()
                if not value:
                    raise RuntimeError("fixture startup failure")
                return value
            wait.side_effect = check_once
            try:
                return coordinator.start_public_tunnel()
            finally:
                server.return_value.shutdown.assert_called_once()
                server.return_value.server_close.assert_called_once()

    def test_announced_url_requires_health_and_retries(self):
        calls = []
        def health(origin, path):
            self.assertEqual(origin, URL)
            self.assertEqual(path, "/ci/health")
            calls.append(origin)
            if len(calls) == 1:
                raise OSError("unreachable")
            return coordinator.health_document()
        self.assertEqual(self.run_bootstrap(health), URL)
        self.assertEqual(len(self.children), 2)
        self.children[0].terminate.assert_called_once()
        self.children[1].terminate.assert_not_called()
        self.assertEqual(coordinator.processes, [self.children[1]])
        diagnostic = (self.out / "tunnel-diagnostics.log").read_text()
        self.assertIn("<temporary-url>", diagnostic)
        self.assertNotIn(URL, diagnostic)

    def test_wrong_run_never_accepted_and_all_failed_children_stopped(self):
        with self.assertRaisesRegex(RuntimeError, "three bounded attempts"):
            self.run_bootstrap(lambda origin, path: {"run": "999"})
        self.assertEqual(len(self.children), 3)
        self.assertEqual(coordinator.processes, [])
        for child in self.children:
            child.terminate.assert_called_once()

    def test_health_probe_real_loopback_socket(self):
        server = coordinator.http.server.ThreadingHTTPServer(("127.0.0.1", 0), coordinator.TunnelProbe)
        import threading
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            origin = "http://127.0.0.1:" + str(server.server_address[1])
            self.assertEqual(coordinator.http_json(origin, "/ci/health"), coordinator.health_document())
            with self.assertRaises(coordinator.urllib.error.HTTPError) as caught:
                coordinator.http_json(origin, "/api/v1/register")
            self.assertEqual(caught.exception.code, 404)
        finally:
            server.shutdown()
            server.server_close()
            thread.join(timeout=3)

class IceGateTests(unittest.TestCase):
    def setUp(self):
        self.pause = MagicMock()
        self.resume = MagicMock()
        self.stop_signal = MagicMock()
        self.gate = coordinator.IceGate(self.pause, self.resume, self.stop_signal)

    def test_direct_proof_and_fallback_order_and_idempotence(self):
        self.assertFalse(self.gate.phase("ice-ready", "a", {"selected": True}, {"a"})["relayPaused"])
        self.pause.assert_not_called()
        self.assertTrue(self.gate.phase("ice-ready", "b", {"selected": True}, {"a","b"})["relayPaused"])
        self.gate.phase("ice-ready", "a", {"selected": True}, {"a","b"})
        self.pause.assert_called_once()
        self.assertTrue(self.gate.phase("ice-proven", "a", {"direct": True}, {"a"})["relayPaused"])
        self.resume.assert_not_called()
        self.assertFalse(self.gate.phase("ice-proven", "b", {"direct": True}, {"a","b"})["relayPaused"])
        self.gate.phase("ice-proven", "a", {"direct": True}, {"a","b"})
        self.resume.assert_called_once()
        self.assertTrue(self.gate.verified())
        self.assertFalse(self.gate.phase("relay-restored", "a", {}, {"a"})["signalStopped"])
        self.stop_signal.assert_not_called()
        self.assertTrue(self.gate.phase("relay-restored", "b", {}, {"a","b"})["signalStopped"])
        self.gate.phase("relay-restored", "a", {}, {"a","b"})
        self.stop_signal.assert_called_once()

    def test_fallback_does_not_count_as_direct(self):
        self.gate.phase("ice-ready", "a", {"selected": True}, {"a"})
        state = self.gate.phase("ice-ready", "b", {"selected": False}, {"a","b"})
        self.assertFalse(state["relayPaused"])
        self.pause.assert_not_called()
        with self.assertRaisesRegex(ValueError, "without stopped"):
            self.gate.phase("ice-proven", "a", {"direct": True}, {"a"})
        self.gate.phase("ice-proven", "a", {"direct": False}, {"a"})
        self.gate.phase("ice-proven", "b", {"direct": False}, {"a","b"})
        self.assertFalse(self.gate.verified())
        self.resume.assert_not_called()
        self.gate.phase("relay-restored", "a", {}, {"a"})
        self.gate.phase("relay-restored", "b", {}, {"a","b"})
        self.stop_signal.assert_called_once()

    def test_disagreeing_direct_result_and_changed_votes_never_pass(self):
        self.gate.phase("ice-ready", "a", {"selected": True}, {"a"})
        with self.assertRaises(ValueError):
            self.gate.phase("ice-ready", "a", {"selected": False}, {"a"})
        self.gate.phase("ice-ready", "b", {"selected": True}, {"a","b"})
        self.gate.phase("ice-proven", "a", {"direct": True}, {"a"})
        self.gate.phase("ice-proven", "b", {"direct": False}, {"a","b"})
        self.assertFalse(self.gate.verified())
        self.resume.assert_called_once()

class GameSoakGateTests(unittest.TestCase):
    def setUp(self):
        self.now = 100.0
        self.gate = coordinator.GameSoakGate(lambda: self.now)
        self.both = {"a", "b"}

    def test_actual_elapsed_intervals_and_idempotence(self):
        self.gate.phase("game-fallback", {"a"})
        self.assertIsNone(self.gate.start)
        self.gate.phase("game-fallback", self.both)
        self.assertEqual(self.gate.start, 100.0)
        for i in range(1, 5):
            self.now += 30
            self.gate.phase(f"game-soak-{i}", {"a"})
            self.assertEqual(len(self.gate.intervals), i-1)
            self.gate.phase(f"game-soak-{i}", self.both)
            self.gate.phase(f"game-soak-{i}", self.both)
        self.assertTrue(self.gate.verified())
        self.assertEqual(self.gate.seconds(), 120.0)
        self.gate.phase("game-fallback", self.both)
        self.assertEqual(self.gate.seconds(), 120.0)

    def test_reject_early_and_skipped_round(self):
        with self.assertRaisesRegex(RuntimeError, "too early or out of order"):
            self.gate.phase("game-soak-1", self.both)
        self.gate.phase("game-fallback", self.both)
        self.now += 29.9
        with self.assertRaisesRegex(RuntimeError, "too early or out of order"):
            self.gate.phase("game-soak-1", self.both)
        self.now += 1
        with self.assertRaisesRegex(RuntimeError, "too early or out of order"):
            self.gate.phase("game-soak-2", self.both)
        self.assertFalse(self.gate.verified())
        self.assertEqual(self.gate.seconds(), 0)

    def test_game_ice_phase_order(self):
        self.assertEqual(coordinator.GAME_ICE_PHASES, (
            "game-ready", "game-joined", "game-message", "ice-ready",
            "game-direct-ready", "game-direct-message", "ice-proven",
            "relay-restored", "game-fallback-ready", "game-fallback",
            "game-soak-1", "game-soak-2", "game-soak-3", "game-soak-4", "game-synced",
        ))

class HLDSGateTests(unittest.TestCase):
    def setUp(self):
        self.host = {"hldsMap": "", "hldsFolder": "", "hldsQueries": 0,
                     "hldsProtocol": 0, "hldsServer": True, "hldsListener": True,
                     "hldsLocalUDP": True, "hldsPortEcho": True, "hldsLoopbackA2S": False,
                     "hldsPostMap": False, "hldsPlayerList": False,
                     "hldsClientGameplay": False, "discoveryReceived": False}
        self.remote = dict(self.host, hldsMap="de_dust2", hldsFolder="cstrike",
                           hldsQueries=3, hldsProtocol=48, hldsServer=False,
                           hldsListener=False, hldsLocalUDP=None, hldsLoopbackA2S=None, hldsPostMap=None, hldsPlayerList=True)

    def test_separate_host_local_and_remote_gates(self):
        self.assertTrue(coordinator.valid_hlds_report("a", self.host))
        self.assertTrue(coordinator.valid_hlds_report("b", self.remote))
        evidence = coordinator.hlds_acceptance({"a":self.host,"b":self.remote})
        self.assertTrue(evidence["hldsRemoteVerified"])
        self.assertFalse(evidence["hldsLocalVerified"])
        self.assertFalse(evidence["hldsClientGameplay"])
        self.assertTrue(evidence["hldsLocalUDP"])
        full_local = dict(self.host, hldsMap="de_dust2", hldsFolder="cstrike",
                          hldsQueries=3, hldsProtocol=48, hldsPlayerList=True)
        self.assertTrue(coordinator.hlds_acceptance({"a":full_local,"b":self.remote})["hldsLocalVerified"])
        self.assertFalse(coordinator.hlds_acceptance({"a":self.host})["hldsRemoteVerified"])

    def test_remote_cannot_pass_without_three_real_queries(self):
        for field, invalid in (("hldsMap","dm1"), ("hldsFolder","valve"),
                               ("hldsQueries",2), ("hldsProtocol",True),
                               ("hldsPlayerList",False), ("hldsClientGameplay",True),
                               ("hldsServer",True), ("hldsListener",True),
                               ("hldsLocalUDP",True), ("hldsPortEcho",False), ("hldsPostMap",True), ("discoveryReceived",True)):
            report=dict(self.remote,**{field:invalid})
            self.assertFalse(coordinator.valid_hlds_report("b",report))
            self.assertFalse(coordinator.hlds_acceptance({"a":self.host,"b":report})["hldsRemoteVerified"])
        self.assertFalse(coordinator.valid_hlds_report("a",dict(self.host,hldsPlayerList=True)))
        self.assertFalse(coordinator.valid_hlds_report("a",dict(self.host,hldsListener=False)))
        self.assertEqual(coordinator.HLDS_PHASES, ("hlds-port-ready","hlds-port-echo","hlds-ready","hlds-query-1","hlds-query-2","hlds-query-3","hlds-local-diagnostic"))


class FailedPeerBarrierTests(unittest.TestCase):
    def test_authenticated_failed_peer_stops_later_barriers(self):
        import threading
        import urllib.error
        with patch.object(coordinator, "accounts", {"a":{"token":"fixture-a"},"b":{"token":"fixture-b"}}), \
             patch.object(coordinator, "barriers", {"left":{"a","b"}}), \
             patch.object(coordinator, "results", {}), \
             patch.object(coordinator, "failed_peers", set()):
            server = coordinator.http.server.ThreadingHTTPServer(("127.0.0.1",0),coordinator.Control)
            thread=threading.Thread(target=server.serve_forever,daemon=True)
            thread.start()
            try:
                origin="http://127.0.0.1:"+str(server.server_address[1])
                result=coordinator.http_json(origin,"/ci/result","POST",{"role":"a","ok":False},token="fixture-a")
                self.assertEqual(result,{"recorded":True})
                response=coordinator.http_json(origin,"/ci/barrier","POST",{"role":"b","phase":"left"},token="fixture-b")
                self.assertEqual(response,{"ready":False,"failed":True})
                with self.assertRaises(urllib.error.HTTPError) as err:
                    coordinator.http_json(origin,"/ci/result","POST",{"role":"b","ok":True},token="fixture-b")
                self.assertEqual(err.exception.code,409)
                self.assertEqual(coordinator.http_json(origin,"/ci/result","POST",{"role":"b","ok":False},token="fixture-b"),{"recorded":True})
                self.assertEqual(coordinator.failed_peers,{"a","b"})
                self.assertEqual(coordinator.results,{})
            finally:
                server.shutdown()
                server.server_close()
                thread.join(timeout=3)

class RA1GateTests(unittest.TestCase):
    def test_report_and_clock_require_three_real_progress_windows(self):
        report = {"ra1Engine": coordinator.RA1_ENGINE, "ra1Map": coordinator.RA1_MAP,
                  "ra1Rounds": 3, "ra1ReplayGrowth": 768, "ra1Tx": 6144,
                  "ra1Rx": 6144, "ra1Seconds": 60.1, "ra1Stopped": True,
                  "discoveryReceived": False}
        self.assertTrue(coordinator.valid_ra1_report(report))
        for key, bad in (("ra1Rounds", 2), ("ra1ReplayGrowth", 0), ("ra1Tx", 6143),
                         ("ra1Rx", 0), ("ra1Seconds", 59.9), ("ra1Seconds", float("nan")),
                         ("ra1Stopped", False), ("ra1Engine", "wrong"), ("discoveryReceived", True)):
            self.assertFalse(coordinator.valid_ra1_report(dict(report, **{key: bad})))
        with patch.object(coordinator, "ra1_times", {}):
            both = {"a", "b"}
            coordinator.ra1_record_phase("ra1-ready", both, 99)
            coordinator.ra1_record_phase("ra1-playing", both, 100)
            coordinator.ra1_record_phase("ra1-round-1", {"a"}, 119)
            with self.assertRaisesRegex(RuntimeError, "too early"):
                coordinator.ra1_record_phase("ra1-round-1", both, 119.99)
            self.assertFalse(coordinator.ra1_verified())
            for i in range(1, 4):
                phase = f"ra1-round-{i}"
                coordinator.ra1_record_phase(phase, both, 100+20*i)
                coordinator.ra1_record_phase(phase, both, 100+20*i+1)
            self.assertFalse(coordinator.ra1_verified())
            coordinator.ra1_record_phase("ra1-finished", both, 161)
            self.assertTrue(coordinator.ra1_verified())
            self.assertEqual(coordinator.ra1_times["ra1-round-3"]-coordinator.ra1_times["ra1-playing"], 60)

if __name__ == "__main__":
    unittest.main()
