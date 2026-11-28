#!/usr/bin/env python3
"""Exercise v16 team management through the isolated production Web and MCP."""

import argparse
from contextlib import ExitStack
from dataclasses import dataclass
from functools import partial
from importlib.util import module_from_spec, spec_from_file_location
import json
import os
from pathlib import Path
import re
from tempfile import TemporaryDirectory
from typing import Callable
from urllib.parse import urlsplit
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

_helpers = spec_from_file_location("adm1_ui_smoke", HERE / "adm1-ui-smoke.py")
ui = module_from_spec(_helpers)
_helpers.loader.exec_module(ui)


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

    def heartbeat(self):
        self.sequence += 1
        state = self.call("team_heartbeat", {
            "registrationId": self.registration, "sequence": self.sequence,
            "freeLaunches": self.launches, "freeDispatches": 4,
        })["workspace"]
        assert state["registrationId"] == self.registration and state["connection"] == "online"
        return state

    def status(self):
        status = self.call("team_status", {})
        assert status["supervisorId"] == self.id and status["workspace"]["workspaceId"] == WORKSPACE
        assert status["workspace"]["registrationId"] == self.registration
        return status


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

    call_a = partial(mcp_call, ui.MCP(page.request, base, a_token))
    a_registration = call_a("team_register", {"version": 1, "requestId": identifier(), "capabilities": {
        "operations": a_ops, "runKinds": ["author", "run", "validation"], "engines": ["builtin", "codex"],
        "skillIds": ["test-author"], "maxWorkers": 4, "maxLaunches": 2, "modelModes": ["managed"],
    }})
    a = Supervisor(a_id, a_name, call_a, a_registration["registrationId"], 2)
    assert a_registration["heartbeatIntervalMs"] == 30_000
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


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--evidence-dir", type=Path, required=True)
    parser.add_argument("--browser-executable", type=Path)
    parser.add_argument("--wave", choices=("w1",), required=True)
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
            _, _, result = wave_one(page, base, api_url, ca_file, node, directory, args.evidence_dir, secrets, stack)
        report = json.dumps({"A1": result}, ensure_ascii=False, indent=2) + "\n"
        no_secrets(report, secrets, "team acceptance report")
        (args.evidence_dir / "team4-w1-result.json").write_text(report, encoding="utf-8")
        print(report, end="")
    except (AssertionError, BrowserError) as error:
        message = str(error)
        for secret in secrets:
            if secret:
                message = message.replace(secret, "[redacted]")
        raise SystemExit(f"TEAM-4 {args.wave} failed: {message}") from None


if __name__ == "__main__":
    main()
