"""Native Windows collector smoke test using only disposable loopback sockets.
No game downloads, executable patches, elevated firewall edits or external connections.
"""
import hashlib
import json
import pathlib
import subprocess
import sys
import tempfile
import time
import unittest

HERE = pathlib.Path(__file__).resolve().parent
COLLECTOR = HERE / "collect-windows-game-endpoints.ps1"
CHILD = r"""
import json, socket, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.bind(("127.0.0.1", 0))
listener = socket.socket()
listener.bind(("127.0.0.1", 0))
listener.listen(1)
client = socket.create_connection(("127.0.0.1", listener.getsockname()[1]))
accepted, _ = listener.accept()
print(json.dumps({"udp": s.getsockname()[1], "listen": listener.getsockname()[1],
                  "tcp": client.getsockname()[1]}), flush=True)
sys.stdin.readline()
"""

@unittest.skipUnless(sys.platform == "win32", "requires native Windows CIM socket tables")
class WindowsCollectorTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.children = []
        self.addCleanup(self.stop_children)
        self.target, self.ports = self.spawn()
        self.other, self.other_ports = self.spawn()

    def spawn(self):
        proc = subprocess.Popen([sys.executable, "-u", "-c", CHILD],
                                stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                stderr=subprocess.PIPE, text=True)
        self.children.append(proc)
        line = proc.stdout.readline()
        if not line:
            raise AssertionError("fixture child did not bind sockets")
        return proc, json.loads(line)

    def stop_children(self):
        for proc in self.children:
            if proc.poll() is None:
                proc.terminate()
            proc.communicate(timeout=10)

    def run_capture(self, name, expected=None, process=None):
        path = pathlib.Path(self.temp.name) / name
        proc = self.target if process is None else process
        cmd = ["pwsh", "-NoProfile", "-NonInteractive", "-File", str(COLLECTOR),
               "-ProcessId", str(proc.pid), "-ExpectedExecutable",
               str(expected if expected is not None else sys.executable),
               "-Phase", "HostLobby", "-OutputPath", str(path),
               "-DurationSeconds", "3", "-IntervalMilliseconds", "500"]
        result = subprocess.run(cmd, capture_output=True, text=True, timeout=60)
        return result, path

    def test_real_owned_tcp_udp_and_no_cross_process_leak(self):
        result, path = self.run_capture("owned.json")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        report = json.loads(path.read_text(encoding="utf-8"))
        self.assertEqual(report["schema"], "battle-ex.windows-game-endpoints.v1")
        self.assertEqual(report["pid"], self.target.pid)
        self.assertEqual(report["phase"], "HostLobby")
        self.assertEqual(report["executableSha256"],
                         hashlib.sha256(pathlib.Path(sys.executable).read_bytes()).hexdigest())
        self.assertGreaterEqual(report["sampleCount"], 1)
        self.assertGreaterEqual(report["elapsedMs"], 3000)
        self.assertEqual(report["sampleCount"], len(report["samples"]))
        udp = {row["localPort"] for sample in report["samples"] for row in sample["udp"]}
        tcp = [row for sample in report["samples"] for row in sample["tcp"]]
        self.assertIn(self.ports["udp"], udp)
        self.assertNotIn(self.other_ports["udp"], udp)
        self.assertIn(self.ports["listen"], {row["localPort"] for row in tcp})
        self.assertIn(self.ports["tcp"], {row["localPort"] for row in tcp})
        self.assertNotIn(self.other_ports["listen"], {row["localPort"] for row in tcp})
        self.assertTrue(any(row["localPort"] == self.ports["tcp"] and
                            row["remoteClass"] == "loopback" for row in tcp))
        self.assertTrue(all("remoteAddress" not in row for row in tcp))
        before = path.read_bytes()
        retry, _ = self.run_capture("owned.json")
        self.assertNotEqual(retry.returncode, 0)
        self.assertEqual(path.read_bytes(), before)

    def test_reject_wrong_executable(self):
        result, path = self.run_capture("wrong.json", expected=pathlib.Path(
            sys.executable).with_name("different-file.exe"))
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(path.exists())
        # Existing different executable verifies identity comparison as well.
        alternative = pathlib.Path(__import__("os").environ["WINDIR"]) / "System32" / "cmd.exe"
        result, path = self.run_capture("mismatch.json", expected=alternative)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(path.exists())

    def test_reject_exited_process(self):
        self.target.terminate()
        self.target.wait(timeout=10)
        result, path = self.run_capture("exited.json")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(path.exists())

if __name__ == "__main__":
    unittest.main(verbosity=2)
