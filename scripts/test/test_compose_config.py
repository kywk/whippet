"""Validate the deployment dependency graph without starting Docker containers."""

import json
import os
from pathlib import Path
import subprocess
import unittest


ROOT = Path(__file__).resolve().parents[2]
SERVER = ("compose.server.yml",)
RUNNER = ("compose.runner.yml", "compose.runner.local.yml")


def compose_config(files, profile=None):
    command = ["docker", "compose", "--env-file", os.devnull]
    for filename in files:
        command.extend(["-f", f"deploy/{filename}"])
    if profile:
        command.extend(["--profile", profile])
    return json.loads(subprocess.check_output(
        [*command, "config", "--format", "json"],
        cwd=ROOT,
        env={
            "PATH": os.environ["PATH"],
            "HOME": str(Path.home()),
            "MANAGER_TOKEN": "test-token",
            "POSTGRES_PASSWORD": "test-password",
            "SERVER_URL": "http://server:8080",
            "WORK_DIR": str(ROOT / "deploy/.local/runner"),
            "WHIPPET_PROJECT_NAME": "whippet-config-test",
            "WHIPPET_RUNNER_PROJECT_NAME": "whippet-config-test-runner",
            "WHIPPET_IMAGE_TAG": "config-test",
        },
    ))


class ComposeConfigTest(unittest.TestCase):
    def assert_dependency(self, config, service, dependency, condition):
        edge = config["services"][service]["depends_on"][dependency]
        self.assertEqual(edge["condition"], condition)
        self.assertTrue(edge["required"])

    def test_production_starts_without_seed(self):
        config = compose_config(SERVER)
        self.assertNotIn("seed-local", config["services"])
        self.assert_dependency(config, "server", "migrate", "service_completed_successfully")
        self.assert_dependency(config, "web", "server", "service_healthy")

    def test_local_requires_successful_seed_before_server(self):
        config = compose_config((*SERVER, "compose.server.local.yml"), "local")
        self.assert_dependency(config, "seed-local", "migrate", "service_completed_successfully")
        self.assert_dependency(config, "server", "seed-local", "service_completed_successfully")
        self.assert_dependency(config, "web", "server", "service_healthy")

    def test_runner_uses_the_server_network_and_built_worker_image(self):
        server = compose_config(SERVER)
        runner = compose_config(RUNNER, "build")
        self.assertEqual(server["networks"]["control"]["name"], runner["networks"]["control"]["name"])
        worker_image = runner["services"]["worker"]["image"]
        self.assertEqual(worker_image, "whippet-worker:config-test")
        self.assertEqual(runner["services"]["manager"]["environment"]["WORKER_IMAGE"], worker_image)

    def test_standalone_needs_no_corgi_or_gateway_variables(self):
        # Only the minimal variables in compose_config() are set: no Corgi, no gateway.
        server = compose_config(SERVER)["services"]["server"]["environment"]
        runner = compose_config(RUNNER, "build")["services"]["manager"]["environment"]
        for env in (server, runner):
            leaked = [k for k in env if "AGENT_GATEWAY" in k or "CORGI" in k]
            self.assertEqual(leaked, [])
        self.assertEqual(runner["WHIPPET_MANAGED_AUTHOR"], "false")
        self.assertEqual(runner["WHIPPET_MANAGED_BROWSER"], "false")

    def test_managed_flags_are_overridable_and_old_flag_is_gone(self):
        os.environ["WHIPPET_MANAGED_AUTHOR"] = os.environ["WHIPPET_MANAGED_BROWSER"] = "true"
        try:
            command = ["docker", "compose", "--env-file", os.devnull, "-f", "deploy/compose.runner.yml",
                       "-f", "deploy/compose.runner.local.yml", "config", "--format", "json"]
            env = {"PATH": os.environ["PATH"], "HOME": str(Path.home()), "MANAGER_TOKEN": "t",
                   "SERVER_URL": "https://server:8080", "WORK_DIR": str(ROOT / "deploy/.local/runner"),
                   "WHIPPET_MANAGED_AUTHOR": "true", "WHIPPET_MANAGED_BROWSER": "true"}
            manager = json.loads(subprocess.check_output(command, cwd=ROOT, env=env))["services"]["manager"]["environment"]
        finally:
            del os.environ["WHIPPET_MANAGED_AUTHOR"], os.environ["WHIPPET_MANAGED_BROWSER"]
        self.assertEqual((manager["WHIPPET_MANAGED_AUTHOR"], manager["WHIPPET_MANAGED_BROWSER"]), ("true", "true"))
        self.assertNotIn("WHIPPET_AGENT_GATEWAY_AUTHOR", manager)

    def test_secret_master_key_reaches_server(self):
        self.assertIn("WHIPPET_SECRET_MASTER_KEY", compose_config(SERVER)["services"]["server"]["environment"])


if __name__ == "__main__":
    unittest.main()
