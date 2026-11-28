#!/usr/bin/env python3
"""Exercise v16 team management through the isolated production Web and MCP."""

import argparse
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from dataclasses import dataclass
from functools import partial
from importlib.util import module_from_spec, spec_from_file_location
import json
import os
from pathlib import Path
import re
import shutil
from tempfile import TemporaryDirectory
from threading import Barrier
from time import monotonic
from typing import Callable
from urllib.parse import quote, urlsplit
from uuid import uuid4

from playwright.sync_api import Error as BrowserError, expect, sync_playwright

from team4_codex import codex_mcp, ready_supervisor


HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]
TEAM = "/api/admin/ai/team"
WORKSPACE = "00000000-0000-4000-8000-000000000001"
PROVIDER = "openai-responses"
MANAGED_PROFILE = "wla4-builtin"
CODEX_MODEL = "gpt-6.2-sol"
KEY_A, KEY_ROTATED = "team4-fixture-key-a", "team4-fixture-key-rotated"

def load_local(name, filename):
    spec = spec_from_file_location(name, HERE / filename)
    module = module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


ui = load_local("adm1_ui_smoke", "adm1-ui-smoke.py")
runner = load_local("adm4_local", "adm4-local.py")


def identifier():
    return str(uuid4())


def loopback_url(value, scheme):
    url = urlsplit(value)
    if (url.scheme != scheme or url.hostname != "127.0.0.1" or not url.port or url.username
            or url.path not in ("", "/") or url.query or url.fragment):
        raise ValueError("use the isolated runner's loopback URL")
    return value.rstrip("/")


def no_secrets(text, secrets, location):
    if any(secret in text for secret in secrets):
        raise AssertionError(f"Credential exposed in {location}")


def mcp_call(client, name, arguments, *, error=None):
    result = client.tool(name, arguments)
    payload = result.get("structuredContent")
    assert isinstance(payload, dict), f"{name} returned no structured content"
    if error is not None:
        assert result.get("isError") is True and payload.get("error") == error, f"{name} must return {error}"
    else:
        assert not result.get("isError"), f"Unexpected MCP error from {name}"
    return payload


@dataclass
class Supervisor:
    id: str
    name: str
    call: Callable
    registration: str
    launches: int
    sequence: int = 0
    headers: dict | None = None
    last_heartbeat: float = 0

    def heartbeat(self):
        self.sequence += 1
        state = self.call("team_heartbeat", {
            "registrationId": self.registration, "sequence": self.sequence,
            "freeLaunches": self.launches, "freeDispatches": 4,
        })["workspace"]
        assert state["registrationId"] == self.registration and state["connection"] == "online"
        self.last_heartbeat = monotonic()
        return state

    def status(self):
        status = self.call("team_status", {})
        assert status["supervisorId"] == self.id and status["workspace"]["workspaceId"] == WORKSPACE
        assert status["workspace"]["registrationId"] == self.registration
        return status

    def refresh(self):
        if monotonic() - self.last_heartbeat >= 20:
            self.heartbeat()


def issue_supervisor(page, base, name, mode, launches, secrets):
    operations = ["dispatch", "set_accepting", "cancel"]
    if launches:
        operations += ["launch", "stop"]
    supervisor = ui.api(page, base, "POST", f"{TEAM}/supervisors", 201, {
        "requestId": identifier(), "name": name, "enabled": True, "workspaceIds": [WORKSPACE],
        "operations": operations, "limits": {"workers": 4, "launches": launches}, "modelMode": mode,
    })
    access = ui.api(page, base, "POST", f"{TEAM}/supervisors/{supervisor['id']}/access/{WORKSPACE}", 201, {
        "requestId": identifier(), "expectedTokenId": None,
    })["access"]
    assert access["token"] and urlsplit(access["url"]).path.endswith("/mcp")
    secrets.add(access["token"])
    return supervisor["id"], access["token"], operations


def response_for(page, path, method):
    return page.expect_response(lambda reply: urlsplit(reply.url).path == path and reply.request.method == method)


def supervisor_row(page, name):
    return page.get_by_role("listitem").filter(has=page.get_by_role("heading", name=name, exact=True))


def configure_model(page, supervisor_id, name, *, mode, engine, model, node=None):
    row = supervisor_row(page, name)
    row.get_by_role("button", name=f"設定模型（{name}）", exact=True).click()
    dialog = page.get_by_role("dialog", name="設定模型", exact=True)
    dialog.get_by_label("模型來源", exact=True).select_option(mode)
    dialog.get_by_label("引擎", exact=True).select_option(engine)
    dialog.get_by_label("模型供應商", exact=True).select_option(PROVIDER)
    dialog.get_by_label("模型", exact=True).fill(model)
    profile = MANAGED_PROFILE if mode == "managed" else None
    if profile:
        dialog.get_by_label("部署設定 ID", exact=True).fill(profile)
        dialog.get_by_label("探測節點 ID（選填）", exact=True).fill(node)
    with response_for(page, f"{TEAM}/supervisors/{supervisor_id}/model", "PUT") as saved:
        dialog.get_by_role("button", name="儲存", exact=True).click()
    expected = {"mode": mode, "engine": engine, "provider": PROVIDER, "model": model,
                "profileId": profile, "probeNodeId": node}
    actual = ui.checked(saved.value, 200)["model"]
    assert all(actual[field] == value for field, value in expected.items()), "Wrong supervisor model settings"
    expect(dialog).to_be_hidden()


def set_key(page, supervisor, value, secrets, *, rotate=False):
    row = supervisor_row(page, supervisor.name)
    action = "輪替模型金鑰" if rotate else "設定模型金鑰"
    row.get_by_role("button", name=f"{action}（{supervisor.name}）", exact=True).click()
    dialog = page.get_by_role("dialog", name="更新模型金鑰", exact=True)
    field = dialog.get_by_label("模型 API Key", exact=True)
    assert field.get_attribute("type") == "password" and field.input_value() == ""
    field.fill(value)
    with response_for(page, f"{TEAM}/supervisors/{supervisor.id}/model-key", "PUT") as saved:
        dialog.get_by_role("button", name="儲存", exact=True).click()
    no_secrets(saved.value.text(), secrets, "model Key response")
    configured = ui.checked(saved.value, 200)["model"]
    assert configured["key"]["configured"] is True and configured["missingFields"] == []
    expect(dialog).to_be_hidden()
    return configured


def check_ready(page, supervisor):
    expect(supervisor_row(page, supervisor.name).get_by_text("就緒", exact=True)).to_be_visible(timeout=45_000)
    status = supervisor.status()
    state = status["workspace"]
    assert state["connection"] == "online" and state["readiness"] == "ready" and state["verifiedAt"]
    assert state["probe"]["state"] == "passed" and state["probe"]["configVersion"] == status["model"]["configVersion"]
    return state


def verify_managed(page, supervisor, config_version):
    supervisor.heartbeat()
    row = supervisor_row(page, supervisor.name)
    with response_for(page, f"{TEAM}/supervisors/{supervisor.id}/model/probes", "POST") as started:
        row.get_by_role("button", name=re.compile(r"^(?:重新)?驗證模型（")).click()
    probe = ui.checked(started.value, 202)
    assert probe["id"] and probe["configVersion"] == config_version
    state = check_ready(page, supervisor)
    assert state["probe"]["id"] == probe["id"]
    return probe["id"]


def register_managed(page, base, supervisor_id, name, token, operations, launches):
    mcp = ui.MCP(page.request, base, token)
    call = partial(mcp_call, mcp)
    registration = call("team_register", {"version": 1, "requestId": identifier(), "capabilities": {
        "operations": operations, "runKinds": ["author", "run", "validation"], "engines": ["builtin", "codex"],
        "skillIds": ["test-author"], "maxWorkers": 4, "maxLaunches": launches, "modelModes": ["managed"],
    }})
    assert registration["heartbeatIntervalMs"] == 30_000
    return Supervisor(supervisor_id, name, call, registration["registrationId"], launches, headers=mcp.headers)


def wave_one(page, base, api_url, ca_file, node, directory, evidence, secrets, stack):
    a_name, b_name = "TEAM-4 主管 A", "TEAM-4 主管 B"
    a_id, a_token, a_ops = issue_supervisor(page, base, a_name, "managed", 2, secrets)
    b_id, b_token, _ = issue_supervisor(page, base, b_name, "self_managed", 0, secrets)
    assert a_id != b_id and a_token != b_token

    page.get_by_role("link", name="AI 主管名冊", exact=True).click()
    expect(page.get_by_role("heading", name="AI 主管名冊", exact=True)).to_be_visible()
    page.get_by_label("依 Workspace 篩選", exact=True).select_option(WORKSPACE)
    expect(supervisor_row(page, a_name)).to_have_count(1)
    expect(supervisor_row(page, b_name)).to_have_count(1)
    configure_model(page, a_id, a_name, mode="managed", engine="builtin", model=MANAGED_PROFILE, node=node)
    configure_model(page, b_id, b_name, mode="self_managed", engine="codex", model=CODEX_MODEL)

    a = register_managed(page, base, a_id, a_name, a_token, a_ops, 2)
    assert a.heartbeat()["readiness"] == "needs_configuration"
    unconfigured = a.status()["model"]
    assert unconfigured["missingFields"] == ["apiKey"] and unconfigured["key"] == {"configured": False, "version": 0}
    row_a = supervisor_row(page, a_name)
    page.get_by_role("button", name="重新載入", exact=True).click()
    expect(row_a.get_by_text("已連線", exact=True)).to_be_visible()
    expect(row_a.get_by_text("尚缺 模型金鑰。", exact=True)).to_be_visible()
    a.call("team_probe_start", {"registrationId": a.registration, "configVersion": unconfigured["configVersion"],
                                "requestId": identifier()}, error="model_not_ready")

    codex = stack.enter_context(codex_mcp(directory / "codex-supervisor", f"{api_url}/mcp", b_token,
                                         ca_file=ca_file, skill=REPO / "skills/whippet-manager"))
    verified_b = ready_supervisor(codex, directory / "codex-probe")
    assert verified_b["supervisorId"] == b_id and verified_b["model"] == CODEX_MODEL
    b = Supervisor(b_id, b_name, codex.call, verified_b["registrationId"], 0, sequence=1)
    original_b = check_ready(page, b)
    assert original_b["probe"]["id"] == verified_b["probeId"]

    configured = set_key(page, a, KEY_A, secrets)
    assert configured["key"]["version"] == 1 and configured["configVersion"] == unconfigured["configVersion"] + 1
    first_probe = verify_managed(page, a, configured["configVersion"])
    assert b.heartbeat()["readiness"] == "ready"

    rotated = set_key(page, a, KEY_ROTATED, secrets, rotate=True)
    assert rotated["key"]["version"] == 2 and rotated["configVersion"] == configured["configVersion"] + 1
    after_rotation = a.status()["workspace"]
    assert after_rotation["connection"] == "online" and after_rotation["readiness"] == "needs_probe"
    assert after_rotation["verifiedAt"] is None
    expect(row_a.get_by_text("待驗證", exact=True)).to_be_visible()
    current_b = check_ready(page, b)
    assert (current_b["probe"]["id"], current_b["verifiedAt"]) == (verified_b["probeId"], original_b["verifiedAt"])
    second_probe = verify_managed(page, a, rotated["configVersion"])
    assert first_probe != second_probe
    no_secrets(page.content(), secrets, "supervisor roster")
    page.screenshot(path=evidence / "team4-w1-supervisors.png")
    return a, b, {"workspaceId": WORKSPACE, "managedSupervisorId": a.id, "codexSupervisorId": b.id,
                  "managedProbeIds": [first_probe, second_probe], "codexProbeId": verified_b["probeId"],
                  "missingKeyDenial": "model_not_ready", "rotationAffectedOnlyManagedSupervisor": True}


def wait_state(fetch, matches, label, *supervisors, timeout=65):
    def read():
        for supervisor in supervisors:
            supervisor.refresh()
        return fetch()

    return ui.wait_for(read, matches, label, timeout=timeout)


def worker_detail(page, base, worker_id):
    return ui.api(page, base, "GET", f"{TEAM}/workers/{worker_id}", 200)


def enroll_worker(page, base, supervisor, name, secrets):
    enrolled = ui.api(page, base, "POST", f"{TEAM}/workers", 201,
                      {"requestId": identifier(), "workspaceId": WORKSPACE, "name": name})
    worker, access = enrolled["worker"], enrolled["access"]
    secrets.add(access["token"])
    assert worker["supervisorId"] is None and worker["assignmentVersion"] == 1
    assert worker["origin"]["kind"] == "external" and worker["accessTokenId"] == access["tokenId"]
    assigned = assign_worker(page, base, worker, supervisor)
    return assigned, access["token"]


def assign_worker(page, base, worker, supervisor):
    assigned = ui.api(page, base, "PUT", f"{TEAM}/workers/{worker['id']}/assignment", 200,
                      {"expectedAssignmentVersion": worker["assignmentVersion"], "supervisorId": supervisor.id})
    assert assigned["supervisorId"] == supervisor.id and assigned["workspaceId"] == WORKSPACE
    assert assigned["assignmentVersion"] == worker["assignmentVersion"] + 1
    return assigned


def register_worker(call, worker_id, attempt=None):
    registered = call("team_worker_register", {"version": 1, "requestId": identifier(), "attempt": attempt,
                      "capabilities": {"engine": "codex", "runKinds": ["author"], "skillIds": ["test-author"]}})
    assert registered["workerId"] == worker_id and registered["heartbeatIntervalMs"] == 30_000
    return registered


def worker_heartbeat(call, registration, sequence, attempt=None, *, stopped=False):
    return call("team_worker_heartbeat", {"registrationId": registration, "sequence": sequence,
                "attempt": attempt, "stopped": stopped})


def author_routing(page, base):
    path = f"/api/workspaces/{WORKSPACE}"
    workspace = ui.api(page, base, "GET", path, 200)
    ui.api(page, base, "PATCH", f"{path}/author-engine", 200,
           {"revision": workspace["revision"], "authorEngine": "external"})
    path = f"{TEAM}/workspaces/{WORKSPACE}/routing"
    routing = ui.api(page, base, "GET", path, 200)
    current = ui.api(page, base, "PUT", path, 200, {"revision": routing["revision"], "runKinds": ["author"]})
    assert current["runKinds"] == ["author"] and current["revision"] == routing["revision"] + 1


def queue_author(page, base, label):
    route, _ = ui.author_draft(page, base, WORKSPACE, label)
    workspace = ui.api(page, base, "GET", f"/api/workspaces/{WORKSPACE}", 200)
    page.goto(base + "/")
    rail = page.get_by_role("navigation", name="Workspace 與測試")
    expect(rail.get_by_role("button", name=f"{workspace['name']} · Workspace 首頁", exact=True)).to_be_visible()
    rail.get_by_role("button").filter(has=page.get_by_text(label, exact=True)).click()
    page.get_by_label("測試需求或修改訊息").fill("TEAM4 請核對這個測試的預期結果並回覆。")
    with response_for(page, route + "/messages", "POST") as submitted:
        page.get_by_role("button", name="送出訊息", exact=True).click()
    run = ui.checked(submitted.value, 202)["run"]
    visible = run_detail(page, base, run["id"])
    assert visible["authorEngine"] == "external" and visible["team"]["mode"] == "external"
    assert visible["status"] == "queued" and visible["team"]["attempt"] is None
    return route, run["id"]


def run_detail(page, base, run_id):
    return ui.api(page, base, "GET", f"/api/runs/{run_id}", 200)


def team_dispatch(supervisor, run_id, worker, *, error=None):
    supervisor.refresh()
    return supervisor.call("team_dispatch", {"registrationId": supervisor.registration, "requestId": identifier(),
                           "runId": run_id, "workerId": worker["id"],
                           "expectedAssignmentVersion": worker["assignmentVersion"]}, error=error)


def claim_offer(call, run_id):
    task = call("task_claim", {"requestId": identifier()})["task"]
    assert task and task["runId"] == run_id and task["state"] == "active"
    assert task["contextBundle"]["author"]["skillId"] == "test-author"
    return {field: task[field] for field in ("runId", "attemptId", "leaseId")}


def assert_submit(call, args):
    receipt = call("task_submit", args)
    assert receipt == {"state": "submitted", "appliedRevision": None, "validationRunId": None}
    return receipt


def check_single_reply(page, base, route, run_id, message):
    conversation = ui.api(page, base, "GET", route + "/conversation", 200)
    replies = [row["content"] for row in conversation["messages"]
               if row["role"] == "assistant" and row.get("runId") == run_id]
    assert replies == [message], "The accepted attempt must write exactly one author reply"


def revoke_model_key(page, supervisor, secrets):
    row = supervisor_row(page, supervisor.name)
    row.get_by_role("button", name=f"撤銷模型金鑰（{supervisor.name}）", exact=True).click()
    dialog = page.get_by_role("dialog", name="撤銷模型金鑰", exact=True)
    with response_for(page, f"{TEAM}/supervisors/{supervisor.id}/model-key", "DELETE") as saved:
        dialog.get_by_role("button", name="確認撤銷", exact=True).click()
    no_secrets(saved.value.text(), secrets, "Key revocation response")
    model = ui.checked(saved.value, 200)["model"]
    assert model["key"]["configured"] is False and model["missingFields"] == ["apiKey"]
    expect(dialog).to_be_hidden()
    return model


def start_team_node(page, base, api_url, evidence, secrets, stack):
    node_env = json.loads(os.environ["TEAM4_NODE_ENV"])
    binary = Path(os.environ["TEAM4_MANAGER_BIN"]).resolve(strict=True)
    assert node_env["MAX_WORKERS"] == "1" and node_env["SERVER_URL"].rstrip("/") == api_url
    node_id = "team4-node-" + uuid4().hex[:12]
    issued = ui.api(page, base, "POST", f"{TEAM}/nodes", 201, {
        "requestId": identifier(), "nodeId": node_id, "workspaceIds": [WORKSPACE],
    })
    token = issued["access"]["token"]
    secrets.add(token)
    assert issued["node"]["id"] == node_id and issued["node"]["accessTokenId"] == issued["access"]["tokenId"]
    assert urlsplit(issued["access"]["url"]).scheme == "wss"

    node_dir = evidence / node_id
    node_dir.mkdir(mode=0o700)
    # Scope the one-shot Docker launch failure to this disposable Manager's PATH.
    real_docker = shutil.which("docker")
    assert real_docker, "Docker CLI is required for team node acceptance"
    marker = node_dir / "fail-next-launch"
    shim = node_dir / "docker"
    shim.write_text(f'''#!/usr/bin/env python3
import os
from pathlib import Path
import sys

marker = Path({str(marker)!r})
if len(sys.argv) == 3 and sys.argv[1] == "start" and "-team-worker-" in sys.argv[2] and marker.exists():
    marker.unlink()
    sys.stderr.write("isolated team acceptance launch failure\\n")
    sys.exit(41)
os.execv({real_docker!r}, [{real_docker!r}, *sys.argv[1:]])
''', encoding="utf-8")
    shim.chmod(0o700)
    env = {**os.environ, **node_env, "MANAGER_TOKEN": token, "MANAGER_ID": node_id,
           "WORK_DIR": str(node_dir / "work"), "PATH": f"{node_dir}{os.pathsep}{os.environ['PATH']}"}
    env.pop("TEAM4_NODE_ENV", None)
    env.pop("ADM_SMOKE_ADMIN_KEY", None)
    stack.callback(runner.remove_leftover_workers, node_id)
    process = runner.start(stack, [str(binary)], env, REPO, node_dir / "manager.log")
    return node_id, marker, process


def launch_args(supervisor, node_id, name):
    return {"registrationId": supervisor.registration, "nodeId": node_id, "name": name,
            "requestId": identifier(), "engine": "builtin"}


def launch_race(base, first, second, node):
    barrier = Barrier(2)
    requests = [(person, launch_args(person, node, f"TEAM-4 最後一席 {index}"))
                for index, person in enumerate((first, second), start=1)]

    def launch(person, arguments):
        barrier.wait(timeout=10)
        status, reply = ui.concurrent_post(base + "/mcp", person.headers, {
            "jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": "team_launch", "arguments": arguments},
        })
        assert status == 200 and reply["id"] == 1
        result = reply["result"]
        if result.get("isError"):
            assert result["structuredContent"]["error"] == "no_capacity", "Race loser must fail on the shared physical slot"
            return None
        return person, arguments, result["structuredContent"]["worker"]

    with ThreadPoolExecutor(max_workers=2) as executor:
        pending = [executor.submit(launch, person, arguments) for person, arguments in requests]
        winners = [winner for future in pending if (winner := future.result()) is not None]
    assert len(winners) == 1, "Exactly one team may reserve the last node slot"
    return winners[0], {arguments["name"] for _, arguments in requests}


def wave_two(page, base, api_url, old_node, evidence, secrets, stack, a, b):
    author_routing(page, base)
    external_a, token_a = enroll_worker(page, base, a, "TEAM-4 外部 Worker A", secrets)
    external_b, token_b = enroll_worker(page, base, b, "TEAM-4 外部 Worker B", secrets)
    worker_a, worker_b = (partial(mcp_call, ui.MCP(page.request, base, token)) for token in (token_a, token_b))
    for worker, call in ((external_a, worker_a), (external_b, worker_b)):
        reg = register_worker(call, worker["id"])
        assert reg["directive"] is None and reg["assignmentVersion"] == worker["assignmentVersion"]
        worker_heartbeat(call, reg["registrationId"], 1)

    author = page.context.new_page()
    route, run_id = queue_author(author, base, "TEAM-4 A2 Codex 接單")
    model = revoke_model_key(page, a, secrets)
    assert a.status()["workspace"]["readiness"] == "needs_configuration"
    before = run_detail(page, base, run_id)
    team_dispatch(a, run_id, external_a, error="model_not_ready")
    assert run_detail(page, base, run_id)["team"] == before["team"]
    assert b.heartbeat()["capacity"]["launchable"] == 0
    tasks = b.call("team_list_tasks", {"registrationId": b.registration})["items"]
    assert run_id in {task["runId"] for task in tasks}
    offer = team_dispatch(b, run_id, external_b)
    assert offer["status"] == "queued" and offer["team"]["offerExpiresAt"] and offer["team"]["attempt"] is None
    attempt = claim_offer(worker_b, run_id)
    message = "TEAM-4 A2 已由外部 Worker 核對測試。"
    assert_submit(worker_b, {**attempt, "submitId": identifier(), "output": {"message": message, "requestValidation": False}})
    check_single_reply(page, base, route, run_id, message)
    finished = run_detail(page, base, run_id)
    assert finished["status"] == "succeeded" and finished["team"]["attempt"]["supervisorId"] == b.id
    restored = set_key(page, a, KEY_ROTATED, secrets)
    assert restored["key"]["version"] == model["key"]["version"] + 1
    verify_managed(page, a, restored["configVersion"])

    node, failure, process = start_team_node(page, base, api_url, evidence, secrets, stack)

    def node_state():
        assert process.poll() is None, "Dedicated Manager exited before WSS acceptance"
        return ui.api(page, base, "GET", f"{TEAM}/nodes/{node}", 200)

    ready = wait_state(node_state, lambda state: state["connection"] == "online", "dedicated WSS node", a, b)
    assert ready["capacity"] == {"total": 1, "occupied": 0, "available": 1} and "launch" in ready["operations"]
    old_path = "/api/admin/ai/resources/" + quote(f"manager:{old_node}", safe="")
    legacy = ui.api(page, base, "GET", old_path, 200)
    ui.api(page, base, "POST", old_path + "/actions/pause_dispatch", 200, {"revision": legacy["revision"]})

    legacy_token = ui.api(page, base, "POST", f"/api/workspaces/{WORKSPACE}/agent-tokens", 201,
                          {"name": "TEAM-4 A2 browser lease"})["token"]
    secrets.add(legacy_token)
    browser_mcp = partial(mcp_call, ui.MCP(page.request, base, legacy_token))
    lease = browser_mcp("browser_session_open", {"requestId": identifier()})
    lease_key = {field: lease[field] for field in ("sessionId", "leaseId")}
    wait_state(lambda: browser_mcp("browser_session_status", lease_key), lambda item: item["state"] == "ready",
               "real browser lease", a, b)
    assert node_state()["capacity"] == {"total": 1, "occupied": 1, "available": 0}
    a.call("team_launch", launch_args(a, node, "TEAM-4 無名額"), error="no_capacity")
    browser_mcp("browser_session_close", lease_key)
    wait_state(node_state, lambda state: state["capacity"]["available"] == 1, "browser lease reclaimed", a, b)

    failure.touch(exist_ok=False)
    broken = a.call("team_launch", launch_args(a, node, "TEAM-4 啟動失敗"))["worker"]
    reclaimed = wait_state(lambda: worker_detail(page, base, broken["id"]),
                           lambda item: item["process"]["state"] == "failed" and item["process"]["reclaimed"],
                           "failed launch reclaimed", a, b)
    assert reclaimed["process"]["reason"] == "launch_failed" and not failure.exists()
    leftover = runner.docker("ps", "-aq", "--filter", f"label=whippet.manager.id={node}",
                             "--filter", f"label=whippet.team.worker.id={broken['id']}", check=True)
    assert not leftover.stdout.strip(), "The failed launch left a Docker container behind"
    wait_state(node_state, lambda state: state["capacity"]["available"] == 1, "failed launch released its physical slot", a, b)

    third_name = "TEAM-4 競爭主管"
    c_id, c_token, c_ops = issue_supervisor(page, base, third_name, "managed", 1, secrets)
    c = register_managed(page, base, c_id, third_name, c_token, c_ops, 1)
    a.heartbeat()
    c.heartbeat()
    (winner, request, launched), names = launch_race(base, a, c, node)
    live = wait_state(lambda: worker_detail(page, base, launched["id"]),
                      lambda item: item["process"]["state"] == "ready" and item["connection"] == "online",
                      "the winning managed Worker", a, b, c)
    assert live["supervisorId"] == winner.id and live["origin"]["nodeId"] == node
    assert live["origin"]["createdBySupervisorId"] == winner.id and live["origin"]["launchId"]
    assert winner.call("team_launch", request)["worker"]["id"] == live["id"]
    workers = ui.api(page, base, "GET", f"{TEAM}/workers?workspaceId={WORKSPACE}", 200)["items"]
    assert [item["id"] for item in workers if item["name"] in names] == [live["id"]]
    assert node_state()["capacity"] == {"total": 1, "occupied": 1, "available": 0}
    return {"nodeId": node, "managedWorkerId": live["id"], "launchSupervisorId": winner.id,
            "failedWorkerId": broken["id"], "browserLease": lease_key["leaseId"], "zeroLaunchSupervisorId": b.id,
            "dispatchedRunId": run_id, "claimedAttemptId": attempt["attemptId"], "authorGate": "model_not_ready"}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--evidence-dir", type=Path, required=True)
    parser.add_argument("--browser-executable", type=Path)
    parser.add_argument("--wave", choices=("w1", "w2"), required=True)
    args = parser.parse_args()
    base = loopback_url(args.base_url, "http")
    api_url = loopback_url(os.environ["TEAM4_API_URL"], "https")
    ca_file = Path(os.environ["TEAM4_CA_FILE"]).resolve(strict=True)
    node = os.environ["TEAM4_MANAGER_ID"]
    admin_key = os.environ["ADM_SMOKE_ADMIN_KEY"]
    secrets = {admin_key, KEY_A, KEY_ROTATED}
    try:
        with ExitStack() as stack:
            directory = Path(stack.enter_context(TemporaryDirectory(prefix="team4-codex-", dir=args.evidence_dir)))
            playwright = stack.enter_context(sync_playwright())
            executable = str(args.browser_executable) if args.browser_executable else None
            browser = playwright.chromium.launch(headless=True, executable_path=executable)
            stack.callback(browser.close)
            page = ui.login(browser, base, admin_key, "dev-admin", "?admin=ai")
            a, b, result = wave_one(page, base, api_url, ca_file, node, directory, args.evidence_dir, secrets, stack)
            results = {"A1": result}
            if args.wave == "w2":
                results["A2"] = wave_two(page, base, api_url, node, args.evidence_dir, secrets, stack, a, b)
        report = json.dumps(results, ensure_ascii=False, indent=2) + "\n"
        no_secrets(report, secrets, "team acceptance report")
        (args.evidence_dir / f"team4-{args.wave}-result.json").write_text(report, encoding="utf-8")
        print(report, end="")
    except (AssertionError, BrowserError) as error:
        message = str(error)
        for secret in secrets:
            if secret:
                message = message.replace(secret, "[redacted]")
        raise SystemExit(f"TEAM-4 {args.wave} failed: {message}") from None


if __name__ == "__main__":
    main()
