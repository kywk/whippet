"""Run from the repository root with python3 -B deploy/test_release.py."""
import base64
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import release


class ReleaseTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name).resolve()
        for name in ("ca.crt", "server.crt", "server.key"):
            (root / name).touch()
        self.path = root / "settings"
        self.common = dict(WHIPPET_IMAGE_TAG="test-26", MANAGER_TOKEN=secrets.token_hex(32),
                           WHIPPET_SERVER_CA_PATH=root / "ca.crt")
        self.server = dict(self.common, WHIPPET_PROJECT_NAME="test-server",
                           WHIPPET_ADMIN_TOKEN=secrets.token_hex(32),
                           POSTGRES_PASSWORD=secrets.token_hex(32),
                           WHIPPET_SECRET_MASTER_KEY=base64.b64encode(os.urandom(32)).decode(),
                           WHIPPET_PUBLIC_ORIGIN="https://example.invalid",
                           WHIPPET_SERVER_TLS_DIR=root, SERVER_PORT=18081, WEB_PORT=18080)
        self.runner = dict(self.common, WHIPPET_RUNNER_PROJECT_NAME="test-runner",
                           MANAGER_ID="test-node", WORK_DIR=root, MAX_WORKERS=1,
                           SERVER_URL="https://example.invalid", DOCKER_SOCKET_PATH=root / "socket")

    def write(self, data):
        self.path.write_text("".join(f"{k}={v}\n" for k, v in data.items()))
        self.path.chmod(0o600)

    @patch.object(Path, "is_socket", return_value=True)
    @patch.dict(os.environ, COMPOSE_PROFILES="local", WHIPPET_IMAGE_TAG="latest")
    def test_compose(self, _socket):
        real = subprocess.run
        calls = []

        def intercept(cmd, **kwargs):
            calls.append(cmd)
            self.assertNotIn("COMPOSE_PROFILES", kwargs["env"])
            self.assertEqual(kwargs["env"]["WHIPPET_IMAGE_TAG"], "test-26")
            if "config" in cmd:
                return real(cmd, **kwargs)
            self.assertTrue("inspect" in cmd or "up" in cmd)
            return subprocess.CompletedProcess(cmd, 0, b"")

        with patch.object(subprocess, "run", intercept):
            for role, data in (("server", self.server), ("runner", self.runner)):
                self.write(data)
                calls.clear()
                release.run(role, self.path, False)
                self.assertEqual(len(calls), 1)
                self.assertEqual(calls[0][-2:], ["config", "--quiet"])
                release.run(role, self.path, True)
                self.assertIn("whippet-" + ("worker" if role == "runner" else "web") + ":test-26",
                              calls[-2])
                self.assertIn("--no-build", calls[-1])
                self.assertIn("never", calls[-1])
                self.assertEqual(calls[-1][calls[-1].index("180")+1:],
                                 ["manager"] if role == "runner" else ["server", "web"])

    @patch.object(subprocess, "run")
    def test_missing_image_stops_before_up(self, command):
        self.write(self.server)
        command.side_effect = [subprocess.CompletedProcess([], 0, b""),
                               subprocess.CompletedProcess([], 0, b"whippet-web:test-26"),
                               subprocess.CalledProcessError(1, ["docker", "image", "inspect"])]
        with self.assertRaises(subprocess.CalledProcessError):
            release.run("server", self.path, True)
        self.assertEqual(command.call_count, 3)
        self.assertIn("inspect", command.call_args[0][0])

    @patch.object(subprocess, "run")
    def test_reject_before_compose(self, command):
        for change in (dict(WHIPPET_ADMIN_TOKEN=self.common["MANAGER_TOKEN"]),
                       dict(WHIPPET_SECRET_MASTER_KEY="invalid"), dict(WEB_PORT=18081),
                       dict(COMPOSE_PROFILES="local"), dict(WHIPPET_IMAGE_TAG="latest"),
                       dict(WHIPPET_PUBLIC_ORIGIN="http://example.invalid")):
            self.write(dict(self.server, **change))
            with self.assertRaises(ValueError):
                release.run("server", self.path, True)
        self.write(self.runner)
        with self.assertRaisesRegex(ValueError, "DOCKER_SOCKET_PATH"):
            release.run("runner", self.path, False)
        self.path.chmod(0o644)
        with self.assertRaisesRegex(ValueError, "權限"):
            release.run("runner", self.path, True)
        command.assert_not_called()


if __name__ == "__main__":
    unittest.main()
