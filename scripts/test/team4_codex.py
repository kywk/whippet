"""Use the actual Codex client for isolated Whippet team acceptance."""

from contextlib import contextmanager
import json
import os
from pathlib import Path
from queue import Empty, Queue
import re
import shutil
import subprocess
from threading import Thread
from time import monotonic, sleep
from urllib.parse import urlsplit
from uuid import uuid4


SERVER = "whippet-manager"
TOKEN_ENV = "WHIPPET_TEAM_ACCEPTANCE_TOKEN"
MODEL = "gpt-6.2-sol"
CHALLENGE = re.compile(r"WHIPPET_PROBE:[0-9a-f-]{36}")


class CodexMCP:
    def __init__(self, process, directory):
        self.process = process
        self.replies = Queue()
        self.request_id = 0
        self.next_tool_call = 0.0
        Thread(target=self._read, daemon=True).start()
        self.request("initialize", {
            "clientInfo": {"name": "whippet-team-acceptance", "version": "1.0"},
            "capabilities": {"experimentalApi": True},
        })
        self._write({"method": "initialized"})
        thread = self.request("thread/start", {
            "cwd": str(directory), "model": MODEL, "ephemeral": True, "sandbox": "read-only",
        })
        self.thread_id = thread["thread"]["id"]

    def _read(self):
        try:
            for line in self.process.stdout:
                message = json.loads(line)
                if "id" in message:
                    self.replies.put(message)
        finally:
            self.replies.put(None)

    def _write(self, message):
        self.process.stdin.write(json.dumps(message) + "\n")
        self.process.stdin.flush()

    def request(self, method, params, timeout=40):
        self.request_id += 1
        self._write({"id": self.request_id, "method": method, "params": params})
        end = monotonic() + timeout
        while monotonic() < end:
            try:
                response = self.replies.get(timeout=max(0, end - monotonic()))
            except Empty:
                break
            if response is None:
                raise AssertionError(f"Codex app server stopped during {method}")
            if response.get("id") != self.request_id:
                continue
            if "error" in response:
                error = response["error"]
                detail = str(error.get("message", ""))
                raise AssertionError(f"Codex {method} returned JSON-RPC error {error.get('code')}: {detail[-300:]}")
            return response["result"]
        raise AssertionError(f"Codex {method} timed out")

    def has_skill(self, expected):
        result = self.request("skills/list", {"cwds": [str(expected.parents[3])]})
        return any(
            skill.get("name") == SERVER and skill.get("enabled") and Path(skill["path"]) == expected
            for entry in result["data"] for skill in entry["skills"]
        )

    def tools(self):
        result = self.request("mcpServerStatus/list", {"threadId": self.thread_id, "serverName": SERVER})
        return set(next(entry["tools"] for entry in result["data"] if entry["name"] == SERVER))

    def call(self, name, arguments, *, error=None):
        # Drive the real client within the Server's per-token refill rate.
        sleep(max(0, self.next_tool_call - monotonic()))
        self.next_tool_call = monotonic() + 1.05
        try:
            result = self.request("mcpServer/tool/call", {
                "threadId": self.thread_id, "server": SERVER, "tool": name, "arguments": arguments,
            })
        except AssertionError as failure:
            raise AssertionError(f"{name}: {failure}") from None
        if error is not None:
            code = (result.get("structuredContent") or {}).get("error")
            assert result.get("isError") and code == error, f"{name} did not return the expected {error}"
            return code
        assert not result.get("isError"), f"Codex MCP {name} failed"
        if "structuredContent" in result:
            return result["structuredContent"]
        return json.loads(result["content"][0]["text"])


@contextmanager
def codex_mcp(directory, url, token, *, ca_file=None, skill=None):
    """Connect a private, ephemeral Codex session to one loopback MCP server."""
    endpoint = urlsplit(url)
    if (endpoint.hostname != "127.0.0.1" or endpoint.scheme not in {"http", "https"}
            or not endpoint.port or endpoint.username or endpoint.query or endpoint.fragment):
        raise ValueError("use the isolated loopback MCP endpoint")
    directory = Path(directory).resolve()
    directory.mkdir(mode=0o700)
    codex_skill = directory / ".agents" / "skills" / SERVER
    if skill:
        shutil.copytree(skill, codex_skill)
    env = dict(os.environ, **{TOKEN_ENV: token})
    if ca_file is not None:
        env["CODEX_CA_CERTIFICATE"] = str(ca_file)
    config = (f"mcp_servers={{ {SERVER}={{ url={json.dumps(url)}, "
              f"bearer_token_env_var={json.dumps(TOKEN_ENV)}, startup_timeout_sec=10 }} }}")
    process = subprocess.Popen(
        ["codex", "app-server", "-c", config], cwd=directory, env=env,
        stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True,
    )
    try:
        client = CodexMCP(process, directory)
        if skill:
            assert client.has_skill(codex_skill / "SKILL.md"), "Codex did not discover the installed supervisor skill"
        yield client
    finally:
        process.stdin.close()
        if process.poll() is None:
            process.terminate()
            try:
                process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()
        process.stdout.close()


def complete_challenge(directory, prompt, model):
    """Run the one model-only step with a separate Codex invocation."""
    assert CHALLENGE.fullmatch(prompt), "expected the fixed synthetic probe challenge"
    env = {key: value for key, value in os.environ.items() if key != TOKEN_ENV}
    result = subprocess.run([
        "codex", "exec", "--ephemeral", "--ignore-user-config", "--skip-git-repo-check",
        "--sandbox", "read-only", "--model", model, "-c", 'model_reasoning_effort="low"', "--json", "-",
    ], cwd=directory, env=env, input=f"Return exactly the next line. Use no tools.\n{prompt}\n",
       text=True, capture_output=True, timeout=22)
    assert result.returncode == 0, "Codex challenge invocation failed"
    events = [json.loads(line) for line in result.stdout.splitlines()]
    items = [event["item"] for event in events if event["type"] == "item.completed"]
    answer = [item["text"] for item in items if item["type"] == "agent_message"]
    no_tools = all(item["type"] in {"agent_message", "reasoning"} for item in items)
    model_called = any(event["type"] == "turn.completed" and event["usage"]["output_tokens"] > 0 for event in events)
    assert no_tools and model_called and answer == [prompt], "Codex model did not complete the fixed challenge"


def ready_supervisor(codex, probe_directory):
    """Register, refresh the heartbeat and attest a Codex model probe through MCP."""
    status = codex.call("team_status", {})
    assert {"team_register", "team_status", "team_heartbeat", "team_probe_start", "team_probe_report"} <= codex.tools()
    model = status["model"]["model"]
    assert (status["model"]["mode"], status["model"]["engine"], status["model"]["provider"], model) == (
        "self_managed", "codex", "openai-responses", MODEL,
    )
    workers = status["limits"]["workers"]
    result = codex.call("team_register", {
        "version": 1, "requestId": str(uuid4()), "capabilities": {
            "operations": ["dispatch", "set_accepting", "cancel"], "runKinds": ["author"],
            "engines": ["codex"], "skillIds": ["test-author"], "maxWorkers": workers,
            "maxLaunches": 0, "modelModes": ["self_managed"],
        },
    })
    registration = result["registrationId"]
    codex.call("team_heartbeat", {
        "registrationId": registration, "sequence": 1, "freeLaunches": 0, "freeDispatches": workers,
    })
    probe = codex.call("team_probe_start", {
        "registrationId": registration, "configVersion": status["model"]["configVersion"], "requestId": str(uuid4()),
    })
    probe_id = probe["probe"]["id"]
    directory = Path(probe_directory).resolve()
    directory.mkdir(mode=0o700)
    complete_challenge(directory, probe["challenge"]["prompt"], model)
    active = codex.call("team_probe_report", {
        "registrationId": registration, "configVersion": status["model"]["configVersion"],
        "probeId": probe_id, "status": "passed",
    })["workspace"]
    assert active["readiness"] == "ready", "Codex supervisor readiness was not recorded"
    return {
        "supervisorId": status["supervisorId"], "registrationId": registration,
        "probeId": probe_id, "model": model, "readiness": active["readiness"],
    }
