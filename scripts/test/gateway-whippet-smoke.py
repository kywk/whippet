#!/usr/bin/env python3
"""Run GW-3 through the Whippet HTTP and MCP entrypoints with synthetic data."""

import argparse
import base64
from contextlib import ExitStack
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import secrets
import socket
import ssl
import subprocess
import tempfile
import threading
import time
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen
import uuid

REPO = Path(__file__).resolve().parents[2]
MODEL = "synthetic"
REPLACEMENT_MODEL = "synthetic-next"
AUTHOR_CAPABILITY = "whippet.author"
EXTERNAL_CAPABILITY = "whippet.author.external"
BROWSER_CAPABILITY = "whippet.browser.verify"
COMPANY_HARNESS = "GW3 company fixture: use the QA checklist."
COMPANY_DOMAIN = "GW3 company fixture: use the Workspace terminology."
COMPANY_SKILLS = ["test-author", "playwright-authoring", "acceptance-summary", "module-authoring", "usecase-healer"]
TERMINAL = {"succeeded", "failed", "cancelled", "timed_out", "interrupted"}
SCRIPT = """import { test, expect } from '@playwright/test'
test('GW-3 synthetic heading', async ({ page }) => {
  await page.setContent('<h1>GW-3 synthetic heading</h1>')
  await expect(page.getByRole('heading')).toHaveText('GW-3 synthetic heading')
})
"""


def request(origin, method, path, body=None, headers=None, expected=(200,), tls=None, raw=False):
    headers = dict(headers or {})
    if body is not None:
        headers["Content-Type"] = "application/json"
    call = Request(origin + path, data=None if body is None else json.dumps(body).encode(), headers=headers, method=method)
    try:
        response = urlopen(call, timeout=20, context=tls)
    except HTTPError as error:
        response = error
    with response:
        payload = response.read()
        if response.status not in expected:
            raise AssertionError(f"{method} {path}: HTTP {response.status}: {payload[:500]!r}")
        if raw:
            return payload
        return json.loads(payload) if payload else None


def until(label, check, seconds=90):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        result = check()
        if result is not None:
            return result
        time.sleep(0.25)
    raise AssertionError(f"timed out waiting for {label}")


def free_port():
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        return probe.getsockname()[1]


def command(*args, input=None):
    return subprocess.run(args, input=input, stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True).stdout.decode().strip()


def stop(process):
    if process.poll() is not None:
        return
    process.terminate()
    try:
        process.wait(timeout=20)
    except subprocess.TimeoutExpired:
        process.kill()
        process.wait()


def service(stack, root, name, executable, values):
    # Keep the Docker client configuration, and use only the fixture's product credentials.
    host = {key: value for key, value in os.environ.items()
            if key in {"PATH", "HOME", "TMPDIR", "SSL_CERT_FILE", "SSL_CERT_DIR"} or key.startswith("DOCKER_")}
    with (root / (name + ".log")).open("wb") as log:
        process = subprocess.Popen([executable], env={**host, **values}, cwd=REPO, stdout=log, stderr=subprocess.STDOUT)
    stack.callback(stop, process)
    return process


def http_fixture(stack, cert, key):
    class Fixture(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def reply(self, status, body, kind="application/json"):
            self.send_response(status)
            self.send_header("Content-Type", kind)
            self.end_headers()
            try:
                self.wfile.write(body if isinstance(body, bytes) else json.dumps(body).encode())
            except (BrokenPipeError, ConnectionResetError, ssl.SSLError):
                pass  # Cancellation closes the synthetic provider request.

        def do_GET(self):
            self.reply(200, b"<!doctype html><h1>GW-3 synthetic site</h1>", "text/html; charset=utf-8")

        def do_POST(self):
            data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            if self.path == "/intent/responses":
                text = "allow"
                self.reply(200, {"status": "completed", "output": [{"type": "message", "content": [{"type": "output_text", "text": text}]}]})
                return
            if self.server is not provider or self.path != "/v1/chat/completions" or self.headers.get("Authorization") != "Bearer " + model_key:
                self.reply(403, {})
                return
            calls.append(data)
            rendered = json.dumps(data["messages"])
            tools = {item["function"]["name"] for item in data.get("tools", [])}
            called_tools = {call["function"]["name"] for entry in data["messages"] for call in entry.get("tool_calls", [])}
            if "GW3-CANCEL" in rendered:
                held.set()
                time.sleep(12)
            tool = None
            if "read_draft" in tools and not called_tools:
                tool, arguments = "read_draft", {}
            elif "update_draft" in tools and "update_draft" not in called_tools:
                tool, arguments = "update_draft", {"script": SCRIPT, "message": "已完成合成標題測試。"}
            if tool:
                message = {"role": "assistant", "content": None, "tool_calls": [{
                    "id": "call_" + uuid.uuid4().hex, "type": "function", "function": {
                        "name": tool, "arguments": json.dumps(arguments),
                    },
                }]}
                finish = "tool_calls"
            else:
                final = {"message": "合成回覆。", "requestValidation": False}
                if not tools:
                    final = {"message": "驗證通過。", "description": "檢查合成頁面的標題。", "backgroundSummary": "以 Playwright 驗證合成頁面。"}
                message = {"role": "assistant", "content": json.dumps(final)}
                finish = "stop"
            self.reply(200, {"id": "chat_" + uuid.uuid4().hex, "model": data["model"], "created": int(time.time()),
                             "choices": [{"index": 0, "message": message, "finish_reason": finish}],
                             "usage": {"prompt_tokens": 64, "completion_tokens": 32, "total_tokens": 96}})

    calls = []
    held = threading.Event()
    model_key = secrets.token_urlsafe(32)
    http = ThreadingHTTPServer(("0.0.0.0", 0), Fixture)
    https = ThreadingHTTPServer(("127.0.0.1", 0), Fixture)
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(cert, key)
    https.socket = context.wrap_socket(https.socket, server_side=True)
    provider = ThreadingHTTPServer(("127.0.0.1", 0), Fixture)
    for server in (http, https, provider):
        threading.Thread(target=server.serve_forever, daemon=True).start()
        stack.callback(server.server_close)
        stack.callback(server.shutdown)
    return http.server_port, https.server_port, provider.server_port, model_key, calls, held


def run(args, root):
    run_tag = uuid.uuid4().hex[:12]
    db_name = "whippet-gw3-smoke-" + run_tag
    node_id = args.node_id or "whippet-node-" + run_tag
    external_node_id = "whippet-mcp-node-" + run_tag
    project_id = "whippet-" + run_tag
    pool_id = args.pool_id or "gw3-" + run_tag
    with ExitStack() as stack:
        gateway_ports = ["-p", "127.0.0.1::8080"] if args.node_direct_image else []
        command("docker", "run", "-d", "--rm", "--name", db_name, *gateway_ports,
                "--tmpfs", "/var/lib/postgresql/data", "-e", "POSTGRES_HOST_AUTH_METHOD=trust",
                "-p", "127.0.0.1::5432", "postgres:16.11-bookworm")
        stack.callback(lambda: subprocess.run(["docker", "stop", "-t", "1", db_name], capture_output=True, check=False))
        port = command("docker", "port", db_name, "5432").split(":")[-1]
        def db_ready():
            status = subprocess.run(["docker", "exec", db_name, "pg_isready", "-q", "-h", "127.0.0.1", "-U", "postgres"], capture_output=True)
            return True if status.returncode == 0 else None
        until("PostgreSQL", db_ready, 30)
        dsn = f"postgres://postgres@127.0.0.1:{port}/"
        cert, key = root / "localhost.crt", root / "localhost.key"
        command("openssl", "req", "-x509", "-nodes", "-newkey", "rsa:2048", "-subj", "/CN=127.0.0.1",
                "-addext", "subjectAltName=IP:127.0.0.1", "-days", "1", "-out", str(cert), "-keyout", str(key))
        site_port, intent_port, provider_port, model_key, model_calls, held = http_fixture(stack, cert, key)
        tls = ssl.create_default_context(cafile=str(cert))
        if args.gateway_origin:
            gateway_origin = args.gateway_origin.rstrip("/")
            gateway_key = args.gateway_admin_token_file.read_text().strip()
        else:
            gateway_port = free_port()
            gateway_origin = f"http://127.0.0.1:{gateway_port}"
            gateway_key = secrets.token_urlsafe(48)
            command("docker", "exec", db_name, "createdb", "-U", "postgres", "gateway")
            gateway_values = {
                "GATEWAY_ADDR": f"127.0.0.1:{gateway_port}", "GATEWAY_ADMIN_TOKEN": gateway_key,
                "GATEWAY_DATABASE_URL": dsn + "gateway?sslmode=disable",
                "GATEWAY_ENCRYPTION_KEY": base64.b64encode(secrets.token_bytes(32)).decode(),
            }
            if args.node_direct_image:
                # Corgi shares only the disposable database container's network namespace.
                gateway_name = "corgi-direct-" + run_tag
                gateway_port = command("docker", "port", db_name, "8080").split(":")[-1]
                gateway_origin = f"http://127.0.0.1:{gateway_port}"
                gateway_values.update(GATEWAY_ADDR="0.0.0.0:8080",
                                      GATEWAY_DATABASE_URL="postgres://postgres@127.0.0.1:5432/gateway?sslmode=disable")
                env_flags = [arg for name in gateway_values for arg in ("-e", name)]
                subprocess.run(["docker", "run", "--rm", "-d", "--name", gateway_name, "--network",
                                "container:" + db_name, *env_flags, args.node_direct_image],
                               env={**os.environ, **gateway_values}, check=True, stdout=subprocess.DEVNULL)
                stack.callback(lambda: subprocess.run(["docker", "stop", "-t", "1", gateway_name], capture_output=True))
                # Verify both directions before accepting "unreachable" as evidence.
                command("docker", "exec", db_name, "bash", "-c", "echo > /dev/tcp/127.0.0.1/5432")
                with socket.create_connection(("127.0.0.1", provider_port), timeout=2):
                    pass
                probe = subprocess.run(["docker", "exec", db_name, "bash", "-c",
                                        f"echo > /dev/tcp/127.0.0.1/{provider_port}"], capture_output=True)
                assert probe.returncode == 1 and b"Connection refused" in probe.stderr, "provider isolation probe failed"
            else:
                service(stack, root, "gateway", args.gateway_binary, gateway_values)
        def gateway(method, path, body=None, expected=(200,), user=None, consumer=None):
            headers = {"Authorization": "Bearer " + (consumer or gateway_key)}
            if user:
                headers["X-Gateway-User-ID"] = user
            return request(gateway_origin, method, "/v1" + path, body, headers, expected)
        def gateway_ready():
            try:
                return gateway("GET", "/admin/projects")
            except (ConnectionError, URLError):
                return None
        until("Gateway", gateway_ready, 30)
        if not args.gateway_origin:
            gateway("PUT", f"/admin/resource-pools/{pool_id}", {"capacity": 1})
        base_policy = {
            "workspace_ids": [], "capabilities": [AUTHOR_CAPABILITY, EXTERNAL_CAPABILITY, BROWSER_CAPABILITY], "tools": [],
            "resource_pools": [pool_id], "model_ids": [MODEL, REPLACEMENT_MODEL], "max_concurrency": 1, "model_request_budget": 200,
        }
        gateway("POST", "/admin/projects", {"id": project_id, "name": "Whippet A4", "policy": base_policy, "limits": base_policy}, (201,))
        managed_route = "node_direct" if args.node_direct_image else "gateway"
        node_route = {"model_route": managed_route}
        node = gateway("POST", "/admin/nodes", {"id": node_id, "name": "Whippet Manager", **node_route, "kind": "manager", "mode": "managed",
                      "pool_id": pool_id, "capacity": 1, "project_ids": [project_id]}, (201,))
        external_node = gateway("POST", "/admin/nodes", {"id": external_node_id, "name": "Whippet MCP", "kind": "worker", "mode": "self_managed",
                                "pool_id": pool_id, "capacity": 1, "project_ids": [project_id]}, (201,))
        endpoint = f"http://127.0.0.1:{provider_port}/v1/chat/completions"
        binding = {"routes": ["node_direct"]} if args.node_direct_image else {
            "endpoint": endpoint, "model": MODEL, "credential": model_key,
        }
        configured = gateway("PUT", f"/admin/projects/{project_id}/models/{MODEL}",
                             {"name": "GW-3 synthetic", "enabled": True, **binding})
        next_binding = binding if args.node_direct_image else {**binding, "model": REPLACEMENT_MODEL}
        gateway("PUT", f"/admin/projects/{project_id}/models/{REPLACEMENT_MODEL}",
                {"name": "GW-3 replacement", "enabled": True, **next_binding})
        if args.node_direct_image:
            assert configured["routes"] == ["node_direct"] and not configured["credential_configured"]
            assert not configured["endpoint"] and not configured["model"]

        manager_token, whippet_admin = secrets.token_urlsafe(48), secrets.token_urlsafe(48)
        api_port = free_port()
        api_origin = f"https://127.0.0.1:{api_port}"
        server_values = {
            "DATABASE_URL": dsn + "postgres?sslmode=disable", "MANAGER_TOKEN": manager_token,
            "WHIPPET_ADMIN_TOKEN": whippet_admin, "WHIPPET_BIND_HOST": "127.0.0.1", "PORT": str(api_port),
            "TLS_CERT_FILE": str(cert), "TLS_KEY_FILE": str(key),
            "WHIPPET_SECRET_MASTER_KEY": base64.b64encode(secrets.token_bytes(32)).decode(),
            "ARTIFACT_DIR": str(root / "artifacts"), "WHIPPET_TOOL_REGISTRY_PATH": str(REPO / "contracts/tools/registry.json"),
            "WHIPPET_SKILLS_PATH": str(REPO / "runtimes/worker/skills"),
            "WHIPPET_AGENT_GATEWAY_URL": gateway_origin, "WHIPPET_AGENT_GATEWAY_PROJECT_ID": project_id,
            "WHIPPET_AGENT_GATEWAY_NODE_ID": node_id,
            "WHIPPET_AGENT_GATEWAY_NODE_TOKEN": node["token"], "WHIPPET_AGENT_GATEWAY_MANAGER_ID": node_id,
            "WHIPPET_AGENT_GATEWAY_MODEL_IDS": ",".join((MODEL, REPLACEMENT_MODEL)),
            "WHIPPET_AGENT_GATEWAY_EXTERNAL_NODE_ID": external_node_id, "WHIPPET_AGENT_GATEWAY_EXTERNAL_NODE_TOKEN": external_node["token"],
        }
        bootstrap = service(stack, root, "bootstrap", args.server_binary, {
            name: value for name, value in server_values.items() if not name.startswith("WHIPPET_AGENT_GATEWAY_")
        })
        def api(method, path, body=None, expected=(200,), raw=False):
            return request(api_origin, method, "/api" + path, body, {"X-Whippet-Admin-Token": whippet_admin}, expected, tls, raw)
        def api_ready():
            try:
                return request(api_origin, "GET", "/readyz", tls=tls)
            except (ConnectionError, URLError):
                return None
        until("Whippet", api_ready, 30)
        workspace = api("POST", "/workspaces", {"name": "GW-3 integrated workspace"}, (201,))["id"]
        other = api("POST", "/workspaces", {"name": "Other workspace"}, (201,))["id"]
        configure_workspace(db_name, workspace, site_port)
        gateway("PUT", f"/admin/projects/{project_id}/workspaces/{workspace}", {"name": "GW-3 integrated workspace", "enabled": True})
        gateway("PUT", f"/admin/projects/{project_id}/workspaces/{other}", {"name": "Unassigned workspace", "enabled": True})
        registry = json.loads((REPO / "contracts/tools/registry.json").read_text())
        policy = {**base_policy, "workspace_ids": [workspace, other], "tools": sorted(tool["name"] for tool in registry["tools"])}
        project = gateway("GET", f"/admin/projects/{project_id}")
        gateway("PUT", f"/admin/projects/{project_id}/policy", {"expected_version": project["policy_version"], "limits": policy, "policy": policy})
        project_key = gateway("POST", f"/admin/projects/{project_id}/keys", {
            "name": "Whippet server", "workspace_ids": [workspace],
        }, (201,))["token"]
        other_key = gateway("POST", f"/admin/projects/{project_id}/keys", {
            "name": "Unassigned consumer", "workspace_ids": [other],
        }, (201,))["token"]
        managed_id, external_id, browser_id = "author-" + run_tag, "external-" + run_tag, "verify-" + run_tag
        for agent_id, capability, model_route, model_id, budget in (
            (managed_id, AUTHOR_CAPABILITY, managed_route, MODEL, 8),
            # The Whippet MCP bridge claims on behalf of its own agent. Its Corgi node has no model.
            (external_id, EXTERNAL_CAPABILITY, "none", "", 0),
            # Managed node routes require a positive reservation; browser verification makes no model call.
            (browser_id, BROWSER_CAPABILITY, managed_route, MODEL, 1),
        ):
            config = {
                "id": agent_id, "name": capability, "enabled": True, "capability": capability,
                "model_route": model_route, "model_id": model_id, "model_requests": budget,
                "tools": [] if capability == BROWSER_CAPABILITY else policy["tools"],
                "pricing": {"kind": "free", "amount_minor": 0, "currency": ""},
            }
            customize = args.company_snapshot and capability != BROWSER_CAPABILITY
            if customize:
                config.update(harness=COMPANY_HARNESS, skills=COMPANY_SKILLS)
            gateway("POST", "/admin/company-agents", config, (201,))
            assignment = f"/admin/projects/{project_id}/workspaces/{workspace}/agents/{agent_id}"
            gateway("PUT", assignment, {"allow_project_customization": customize})
            if customize:
                gateway("PATCH", assignment, {"domain_instructions": COMPANY_DOMAIN, "skills": COMPANY_SKILLS})
        assigned = gateway("GET", f"/agents?workspace_id={workspace}", user="dev-admin", consumer=project_key)["agents"]
        assert {agent["id"] for agent in assigned} == {managed_id, external_id, browser_id}
        assert not gateway("GET", f"/agents?workspace_id={other}", user="dev-qa", consumer=other_key)["agents"]
        for agent in assigned:
            denied = gateway("POST", "/tasks", {"workspace_id": other, "agent_id": agent["id"],
                             "input": {"run_id": run_tag}, "idempotency_key": run_tag},
                             (404,), user="dev-qa", consumer=other_key)
            assert denied["error"]["code"] == "not_found"
        override = gateway("POST", "/tasks", {"workspace_id": workspace, "agent_id": managed_id, "input": {"run_id": run_tag},
                           "idempotency_key": run_tag, "model_id": REPLACEMENT_MODEL}, (400,), user="dev-admin", consumer=project_key)
        assert override["error"]["code"] == "invalid_request"
        print(json.dumps({"entry": "workspace-assignment", "assignedAgents": len(assigned), "unassigned": 404,
                          "modelOverride": 400}), flush=True)
        stop(bootstrap)
        server_values["WHIPPET_AGENT_GATEWAY_PROJECT_KEY"] = project_key
        if args.node_direct_image:
            server_values.update(WHIPPET_AGENT_GATEWAY_MODEL_ROUTE="node_direct",
                                 WHIPPET_AGENT_GATEWAY_DIRECT_MODELS=json.dumps({
                                     model: {"endpoint": endpoint, "model": model, "credential_env": "SMOKE_PROVIDER_KEY"}
                                     for model in (MODEL, REPLACEMENT_MODEL)
                                 }), SMOKE_PROVIDER_KEY=model_key)
        server_process = service(stack, root, "whippet", args.server_binary, server_values)
        until("Whippet with Gateway", api_ready, 30)
        def restart_whippet():
            nonlocal server_process
            stop(server_process)
            server_process = service(stack, root, "whippet-restart", args.server_binary, server_values)
            until("Whippet restart", api_ready, 30)
        service(stack, root, "manager", args.manager_binary, {
            "SERVER_URL": api_origin, "SERVER_CA_FILE": str(cert), "MANAGER_TOKEN": manager_token,
            "MANAGER_ID": node_id, "WORKER_IMAGE": args.worker_image, "WORK_DIR": str(root / "work"),
            "MAX_WORKERS": "1", "WHIPPET_AGENT_GATEWAY_AUTHOR": "true",
            "WHIPPET_TOOL_REGISTRY_PATH": str(REPO / "contracts/tools/registry.json"),
            "WHIPPET_AUTHOR_INTENT_BASE_URL": f"https://127.0.0.1:{intent_port}/intent",
            "WHIPPET_AUTHOR_INTENT_API_KEY": secrets.token_urlsafe(32), "WHIPPET_AUTHOR_INTENT_MODEL": MODEL,
            "WHIPPET_AUTHOR_INTENT_CA_FILE": str(cert),
        })
        def node_ready():
            agents = gateway("GET", "/admin/nodes")["nodes"]
            ready_ids = {item["node_id"] for item in agents if item["status"] in ("online", "busy")}
            return True if {node_id, external_node_id} <= ready_ids else None
        until("Whippet Manager connected to Gateway", node_ready, 45)

        check = Acceptance(api, gateway, api_origin, tls, workspace, other, project_id, project_key, model_calls, pool_id,
                           external_id if args.company_snapshot else None)
        old_validation = None
        if not args.external_only:
            legacy = check.new_test("GW3 legacy report")
            initial = api("PUT", f"/tests/{legacy['test']}/draft", {
                "editingSessionId": legacy["session"], "revision": legacy["revision"], "script": SCRIPT,
            })
            old_validation = check.validate(legacy, initial)
            old_report = check.report_digest(old_validation)
        route = f"/admin/workspaces/{workspace}/agent-gateway"
        old_claim = check.start_legacy_claim() if args.external_only else None
        mapping = {"mode": "gateway", "authorAgentId": managed_id, "externalAgentId": external_id, "browserAgentId": browser_id}
        api("PUT", route, {**mapping, "browserAgentId": "unassigned-" + run_tag}, (404,))
        assert api("GET", route)["mode"] == "legacy"
        api("PUT", route, mapping)
        if old_claim:
            check.finish_legacy_claim(*old_claim)
        print(json.dumps({"phase": "ready", "projectId": project_id, "workspaceId": workspace, "nodeId": node_id, "poolId": pool_id,
                          "legacyValidationRunId": old_validation}), flush=True)
        if args.before_author_ready_file:
            ready = {"gatewayOrigin": gateway_origin, "projectId": project_id, "workspaceId": workspace, "nodeId": node_id, "poolId": pool_id}
            args.before_author_ready_file.write_text(json.dumps(ready))
        if args.start_author_file:
            until("parent author start signal", lambda: True if args.start_author_file.is_file() else None, 300)
        if not args.external_only:
            for engine in ("builtin", "vercel", "pi"):
                start = len(model_calls)
                run_id, task = check.managed(engine, node_id if args.node_direct_image else None, browser_id)
                assert task["agent_id"] == managed_id
                expected_model = MODEL if engine == "builtin" else REPLACEMENT_MODEL
                assert any(call["model"] == expected_model for call in model_calls[start:])
                body = json.loads(command("docker", "exec", db_name, "psql", "-U", "postgres", "-Atc",
                                  f"SELECT submission FROM gateway_author_dispatches WHERE run_id='{uuid.UUID(run_id)}'"))
                assert body == {"workspace_id": workspace, "agent_id": managed_id, "input": {"run_id": run_id},
                                "idempotency_key": run_id}
                if engine == "builtin":
                    gateway("PATCH", f"/admin/company-agents/{managed_id}", {"model_id": REPLACEMENT_MODEL})
                    replay = gateway("POST", "/tasks", body, (202,), user="dev-admin", consumer=project_key)
                    assert replay["task_id"] == task["task_id"]
                    print(json.dumps({"entry": "model-change-replay", "agentId": managed_id, "taskId": replay["task_id"]}), flush=True)
        check.mcp_queue(route, restart_whippet if args.external_only else None, not args.gateway_origin)
        check.mcp(site_port)
        if args.node_direct_image or args.external_only:
            check.expired_submit(db_name)
        if args.external_only:
            check.drain_external(route)
            print(json.dumps({"phase": "complete", "externalOnly": True}), flush=True)
        else:
            check.drain(route, held)
            assert check.report_digest(old_validation) == old_report, "legacy validation report changed during cutover"
            print(json.dumps({"phase": "complete", "oldReportPreserved": True, "legacyValidationRunId": old_validation}), flush=True)


def configure_workspace(db_name, workspace, site_port):
    # Seed synthetic scope only. Author, validation, publication and browser
    # operations below always use their regular HTTP or MCP entrypoints.
    target = f"http://host.docker.internal:{site_port}"
    config = json.dumps({"name": "GW-3 integrated workspace", "targets": [{"name": "Synthetic site", "origin": target}],
                         "dependencies": [], "excludedOrigins": [], "loginRoles": [], "timeoutMs": 15000})
    command("docker", "exec", "-i", db_name, "psql", "-v", "ON_ERROR_STOP=1", "-U", "postgres",
            "-v", "workspace=" + workspace, "-v", "config=" + config, input=b"""
UPDATE workspaces SET lifecycle='active',scope_status='confirmed',authorization_revision=1,
                      canonical_config=:'config'::jsonb WHERE id=:'workspace';
""")


class Acceptance:
    def __init__(self, api, gateway, origin, tls, workspace, other, project_id, project_key, model_calls, pool_id, company_external_id):
        self.api, self.gateway, self.origin, self.tls = api, gateway, origin, tls
        self.workspace, self.other, self.project_id, self.project_key = workspace, other, project_id, project_key
        self.model_calls, self.pool_id = model_calls, pool_id
        self.company_external_id = company_external_id
        self.work_path = f"/workspaces/{workspace}"

    def new_test(self, name):
        test = self.api("POST", self.work_path + "/tests", {"name": name, "description": name}, (201,))["id"]
        session = self.api("POST", f"/tests/{test}/editing-session", {}, (200, 201))["session"]
        return {"test": test, "session": session["id"], "revision": session["draft"]["revision"]}

    def author(self, item, content, workspace=None, expected=(202,)):
        scope = "" if workspace is None else "?workspaceId=" + workspace
        reply = self.api("POST", f"/tests/{item['test']}/messages" + scope, {
            "editingSessionId": item["session"], "revision": item["revision"], "content": content,
        }, expected)
        return reply["run"]["id"] if "run" in reply else reply

    def draft(self, item):
        return self.api("GET", f"/tests/{item['test']}/draft")

    def done(self, run_id, expected="succeeded"):
        def status():
            current = self.api("GET", f"/runs/{run_id}")
            return current if current["status"] in TERMINAL else None
        found = until("terminal Whippet run " + run_id, status)
        assert found["status"] == expected, found
        return found

    def validate(self, item, draft):
        validation = draft.get("validationRunId") or self.api("POST", f"/tests/{item['test']}/draft/validate", {
            "editingSessionId": item["session"], "revision": draft["revision"],
        }, (202,))["id"]
        self.done(validation)
        self.report_digest(validation)
        return validation

    def report_digest(self, validation):
        report = self.api("GET", f"/runs/{validation}/artifacts/report.html", raw=True)
        assert b"html" in report[:200].lower(), "invalid Playwright report"
        return hashlib.sha256(report).hexdigest()

    def publish(self, item, draft, validation):
        summary = self.api("POST", f"/tests/{item['test']}/draft/summary", {
            "editingSessionId": item["session"], "revision": draft["revision"], "validationRunId": validation,
        }, (200, 202))["run"]["id"]
        self.done(summary)
        denied = self.api("POST", f"/tests/{item['test']}/publish", {
            "editingSessionId": item["session"], "revision": draft["revision"], "summaryRunId": summary, "confirmed": False,
        }, (400,))
        assert "error" in denied
        result = self.api("POST", f"/tests/{item['test']}/publish", {
            "editingSessionId": item["session"], "revision": draft["revision"], "summaryRunId": summary, "confirmed": True,
        }, (201,))
        return result["id"]

    def gateway_task(self, run_id):
        events, after = [], 0
        while True:
            batch = self.gateway("GET", f"/admin/audit?project_id={self.project_id}&limit=200&after_id={after}")["events"]
            events.extend(batch)
            if len(batch) < 200:
                break
            after = batch[-1]["id"]
        tasks = self.gateway("GET", f"/admin/tasks?project_id={self.project_id}")["tasks"]
        for task in tasks:
            if task["status"] != "succeeded":
                continue
            result = self.gateway("GET", "/tasks/" + task["task_id"], user="dev-admin", consumer=self.project_key)
            if result.get("result_ref", "").startswith("whippet:" + run_id + ":"):
                relevant = [event for event in events if event.get("task_id") == result["task_id"]]
                return result, relevant
        raise AssertionError("Gateway result mapping missing for " + run_id)

    def managed(self, engine, direct_node, browser_id):
        current = self.api("GET", self.work_path + "/agent-runtime")
        self.api("PATCH", self.work_path + "/agent-runtime", {"revision": current["revision"], "profileId": engine, "skillProfiles": {}})
        item = self.new_test("GW3 " + engine)
        prompt = "請撰寫 Playwright 測試，驗證合成頁面的標題。 " + engine
        self.author(item, prompt, self.other, (404,))
        counter = len(self.model_calls)
        run_id = self.author(item, prompt)
        self.done(run_id)
        draft = self.draft(item)
        assert draft["script"] == SCRIPT and draft["scriptOrigin"] == "ai", "candidate missing for " + engine
        task, events = self.gateway_task(run_id)
        assert len(self.model_calls) > counter and task["user_id"] == "dev-admin" and task["workspace_id"] == self.workspace
        if self.company_external_id:
            for call in self.model_calls[counter:]:
                system = call["messages"][0]
                assert system["role"] == "system"
                assert all(text in system["content"] for text in (COMPANY_HARNESS, COMPANY_DOMAIN, "# Use Case healer", "Use only explicitly provided tools"))
        assert any(event.get("tool_id") == "update_draft" for event in events), "Gateway grant missing"
        denied = self.gateway("GET", "/tasks/" + task["task_id"], expected=(404,), user="dev-qa", consumer=self.project_key)
        assert denied["error"]["code"] == "not_found"
        if direct_node:
            attempt = task["attempt"]["attempt_id"]
            receipts = [e for e in events if e.get("attempt_id") == attempt and e.get("node_id") == direct_node
                        and e.get("model_route") == "node_direct"]
            def requests(action, outcome):
                return [e["request_id"] for e in receipts if e["action"] == action and e["outcome"] == outcome]
            reserved = requests("model.reserve", "reserved")
            settled = requests("model.settle", "succeeded")
            assert sorted(reserved) == sorted(settled) and len(set(reserved)) == len(reserved) == len(self.model_calls) - counter
            print(json.dumps({"entry": engine, "modelRoute": "node_direct", "gatewayProviderReachable": False,
                              "taskId": task["task_id"], "attemptId": attempt, "providerCalls": len(reserved),
                              "settled": len(settled), "ownerRead": True, "otherUser": 404}), flush=True)
        before_validation = len(self.model_calls)
        validation = self.validate(item, draft)
        browser_task, browser_events = self.gateway_task(validation)
        assert browser_task["agent_id"] == browser_id and browser_task["capability"] == BROWSER_CAPABILITY
        assert not any(event["action"].startswith("model.") for event in browser_events)
        assert len(self.model_calls) == before_validation
        denied_report = self.gateway("GET", "/tasks/" + browser_task["task_id"], expected=(404,),
                                     user="dev-qa", consumer=self.project_key)
        assert denied_report["error"]["code"] == "not_found"
        print(json.dumps({"entry": "browser-verification", "agentId": browser_id, "taskId": browser_task["task_id"],
                          "validationRunId": validation, "resultRef": browser_task["result_ref"],
                          "reportSha256": self.report_digest(validation), "modelCalls": 0, "otherUser": 404}), flush=True)
        version = self.publish(item, draft, validation)
        print(json.dumps({"entry": engine, "runId": run_id, "gatewayTaskId": task["task_id"], "attemptId": task["attempt"]["attempt_id"],
                          "validationRunId": validation, "versionId": version, "denied": 404}), flush=True)
        return run_id, task

    def mcp_call(self, token, name, arguments, allow_error=False, metadata=None):
        params = {"name": name, "arguments": arguments}
        if metadata:
            params["_meta"] = {"whippet": metadata}
        def admitted():
            response = request(self.origin, "POST", "/mcp", {"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": params}, {
                "Authorization": "Bearer " + token, "Accept": "application/json, text/event-stream",
            }, (200, 429), self.tls)
            return None if response.get("error", {}).get("code") == "rate_limited" else response
        response = until("MCP rate window", admitted, 12)
        result = response.get("result")
        if not result:
            raise AssertionError(f"{name}: {response}")
        if not allow_error:
            assert not result.get("isError"), (name, result)
        return result.get("structuredContent", {}), bool(result.get("isError"))

    def external_engine(self, value):
        current = self.api("GET", self.work_path)
        self.api("PATCH", self.work_path + "/author-engine", {"revision": current["revision"], "authorEngine": value})

    def claim_mcp(self, token, request_id):
        return until("MCP claim assignment", lambda: self.mcp_call(token, "task_claim", {"requestId": request_id})[0].get("task"), 25)

    def check_company_claim(self, task, primary):
        if not self.company_external_id:
            return
        bundle = task["contextBundle"]
        author = bundle["author"]
        assert author["companyAgent"] == {"id": self.company_external_id, "harness": COMPANY_HARNESS, "domainInstructions": COMPANY_DOMAIN}
        expected = ["test-author", "playwright-authoring", "usecase-healer"] if primary == "test-author" else [primary, "usecase-healer"]
        assert [pin["id"] for pin in author["skills"]] == expected and "skillFiles" not in author
        for pin in author["skills"]:
            contents = bundle["skillContents"][pin["id"]]
            assert hashlib.sha256(contents["main"].encode()).hexdigest() == pin["sha256"]
            assert {name: hashlib.sha256(value.encode()).hexdigest() for name, value in contents["references"].items()} == pin["referenceHashes"]

    def start_legacy_claim(self):
        self.external_engine("external")
        token = self.api("POST", self.work_path + "/agent-tokens", {"name": "GW3 pre-cutover lease"}, (201,))["token"]
        item = self.new_test("GW3 pre-cutover author")
        run_id = self.author(item,"請驗證合成標題。")
        task = self.claim_mcp(token,str(uuid.uuid4()))
        assert run_id == task["runId"]
        return token, {key: task[key] for key in ("runId", "attemptId", "leaseId")}

    def finish_legacy_claim(self, token, bound):
        self.mcp_call(token,"task_heartbeat",bound)
        self.mcp_call(token,"task_submit",{**bound,"submitId":str(uuid.uuid4()),
                      "output":{"message":"已完成舊租約。","requestValidation":False}})
        self.done(bound["runId"])
        assert not self.gateway("GET",f"/admin/tasks?project_id={self.project_id}")["tasks"]
        self.external_engine("builtin")
        print(json.dumps({"entry":"mcp-legacy-drained","runId":bound["runId"]}),flush=True)

    def mcp_queue(self, route, restart, test_pool_limits):
        self.external_engine("external")
        team = f"/admin/ai/team/workspaces/{self.workspace}/routing"
        revision = self.api("GET", team)["revision"]
        self.api("PUT", team, {"revision": revision, "runKinds": ["author"]})
        token = self.api("POST", self.work_path + "/agent-tokens", {"name": "GW3 external queue"}, (201,))["token"]
        request_id = str(uuid.uuid4())
        item = self.new_test("GW3 external without browser")
        pool = f"/admin/resource-pools/{self.pool_id}"
        if test_pool_limits:
            self.gateway("PUT", pool, {"capacity": 0})
        try:
            run_id = self.author(item, "請撰寫合成頁面的 Playwright 標題測試。")
            run = self.api("GET", f"/runs/{run_id}")
            assert run["authorEngine"] == "external" and run.get("team") is None, run
            if test_pool_limits:
                queued, _ = self.mcp_call(token, "task_claim", {"requestId": request_id})
                assert queued.get("task") is None and self.api("GET", f"/runs/{run_id}")["status"] == "queued"
                tasks = self.gateway("GET", f"/admin/tasks?project_id={self.project_id}")["tasks"]
                assert any(t["capability"] == EXTERNAL_CAPABILITY and t["status"] == "queued" for t in tasks), tasks
        finally:
            if test_pool_limits:
                self.gateway("PUT", pool, {"capacity": 1})
        task = self.claim_mcp(token, request_id)
        assert task["runId"] == run_id
        self.check_company_claim(task, "test-author")
        bound = {key: task[key] for key in ("runId", "attemptId", "leaseId")}
        assert self.gateway("GET", pool)["occupied_slots"] == 1
        if restart:
            restart()
        if restart or self.company_external_id:
            replay = self.claim_mcp(token, request_id)
            assert all(replay[key] == value for key, value in bound.items())
            assert replay["contextBundle"] == task["contextBundle"]
        self.mcp_call(token, "task_heartbeat", bound)
        tool = {**bound, "callId": str(uuid.uuid4()), "name": "read_draft", "arguments": {}}
        received, _ = self.mcp_call(token, "task_tool_call", tool)
        assert self.mcp_call(token, "task_tool_call", tool)[0] == received
        assert self.mcp_call(token, "task_tool_call", {**tool, "name": "publish"}, allow_error=True)[1]
        submit = {**bound, "submitId": str(uuid.uuid4()), "output": {"message": "提供候選。", "script": SCRIPT, "requestValidation": True}}
        self.mcp_call(token, "task_submit", submit)
        self.mcp_call(token, "task_submit", submit)
        self.done(run_id)
        task, events = self.gateway_task(run_id)
        assert task["capability"] == EXTERNAL_CAPABILITY and any(event.get("tool_id") == "read_draft" for event in events)
        self.validate(item, self.draft(item))
        self.external_engine("builtin")
        print(json.dumps({"entry": "mcp-no-browser", "runId": run_id, "gatewayTaskId": task["task_id"], "poolZeroDenied": test_pool_limits,
                          "restartReplayed": bool(restart), "teamRouteBypassDenied": True}), flush=True)

    def mcp(self, site_port):
        call = self.mcp_call
        request_id = lambda: str(uuid.uuid4())
        token = self.api("POST", self.work_path + "/agent-tokens", {"name": "GW3 scope"}, (201,))["token"]
        other = self.api("POST", f"/workspaces/{self.other}/agent-tokens", {"name": "Other scope"}, (201,))["token"]
        lease, _ = call(token, "browser_session_open", {"requestId": request_id()})
        ids = {k: lease[k] for k in ("sessionId", "leaseId")}
        def browser_state(target):
            actual, _ = call(token, "browser_session_status", ids)
            return actual if actual["state"] == target else None
        until("interactive browser ready", lambda: browser_state("ready"), 20)
        pool = self.gateway("GET", f"/admin/resource-pools/{self.pool_id}")
        assert pool["occupied_slots"] == 1, pool
        assert call(other, "browser_session_status", ids, allow_error=True)[1]
        snap, _ = call(token, "browser_navigate", {"url": f"http://host.docker.internal:{site_port}"}, metadata={**ids, "callId": request_id()})
        assert "GW-3 synthetic site" in json.dumps(snap), snap
        call(token, "browser_session_close", ids)
        until("interactive browser reclaimed", lambda: browser_state("closed"))
        until("Gateway reclaimed browser slot", lambda: True if self.gateway("GET", f"/admin/resource-pools/{self.pool_id}")["occupied_slots"] == 0 else None)

        interactive, _ = call(token, "draft_create", {"requestId": request_id(), "kind": "module", "slug": "gw3-module",
                                                    "name": "MCP module", "description": "MCP hosted synthetic module"})
        start = {"requestId": request_id(), "testId": interactive["testId"],
                 "editingSessionId": interactive["editingSessionId"], "revision": interactive["revision"],
                 "contextRevision": interactive["contextRevision"], "instruction": "請撰寫合成 Module 測試。"}
        task = until("interactive author assignment", lambda: call(token,"author_start",start)[0].get("task"),25)
        self.check_company_claim(task, "module-authoring")
        bound = {k: task[k] for k in ("runId", "attemptId", "leaseId")}
        assert call(other, "task_heartbeat", bound, allow_error=True)[1]
        call(token, "task_tool_call", {**bound, "callId": request_id(), "name": "read_module_draft", "arguments": {}})
        output = {
            "message": "提供合成 Module 候選。", "script": "export function run({ page }: { page: object }): number { return page ? 42 : 0 }",
            "requestValidation": True,
            "module": {"slug": "gw3-module", "moduleKind": "step", "exportName": "run", "signature": "run({ page }): number",
                       "inputs": "page", "returns": "42", "preconditions": "none", "postconditions": "returns 42",
                       "harness": "import { test, expect } from '@playwright/test'\nimport { run } from '@lib/gw3-module'\ntest('module', ({ page }) => expect(run({ page })).toBe(42))\n"},
        }
        call(token, "task_submit", {**bound, "submitId": request_id(), "output": output})
        self.done(task["runId"])
        interactive_item = {"test": interactive["testId"], "session": interactive["editingSessionId"]}
        self.validate(interactive_item, self.draft(interactive_item))
        print(json.dumps({"entry": "mcp-interactive", "sessionId": ids["sessionId"], "runId": task["runId"], "crossTokenDenied": True,
                          "gatewayPoolOccupied": pool["occupied_slots"], "browserReclaimed": True}), flush=True)

        self.external_engine("external")
        token = self.api("POST", self.work_path + "/agent-tokens", {"name": "GW3 external claim"}, (201,))["token"]
        item = self.new_test("GW3 external MCP claim")
        run_id = self.author(item, "請撰寫 Playwright 測試，驗證合成頁面的標題。")
        denied, failed = call(other, "task_claim", {"requestId": request_id()}, allow_error=True)
        assert failed or denied.get("task") is None
        task = self.claim_mcp(token,request_id())
        assert task["runId"] == run_id
        self.check_company_claim(task, "test-author")
        bound = {k: task[k] for k in ("runId", "attemptId", "leaseId")}
        assert call(other, "task_heartbeat", bound, allow_error=True)[1]
        call(token, "task_heartbeat", bound)
        call(token, "task_tool_call", {**bound, "callId": request_id(), "name": "read_draft", "arguments": {}})
        navigate = {**bound, "callId": request_id(), "name": "browser_navigate",
                    "arguments": {"url": f"http://host.docker.internal:{site_port}"}}
        def browser_after_admission():
            page, failed = call(token, "task_tool_call", navigate, allow_error=True)
            if failed:
                assert page.get("error") == "busy", page
                return None
            return page
        page = until("claim browser admission", browser_after_admission, 20)
        assert "GW-3 synthetic site" in json.dumps(page), page
        assert self.gateway("GET", f"/admin/resource-pools/{self.pool_id}")["occupied_slots"] == 1
        submit = {**bound, "submitId": request_id(), "output": {"message": "提供合成標題測試。", "script": SCRIPT, "requestValidation": True}}
        def submit_after_cleanup():
            result, failed = call(token, "task_submit", submit, allow_error=True)
            if failed:
                assert result.get("error") == "busy", result
                return None
            return result
        until("claim browser reclaimed and candidate accepted", submit_after_cleanup)
        self.done(run_id)
        validation = self.validate(item, self.draft(item))
        self.external_engine("builtin")
        print(json.dumps({"entry": "mcp-claim", "runId": run_id, "attemptId": task["attemptId"],
                          "validationRunId": validation, "crossTokenDenied": True, "browserReclaimed": True}), flush=True)

    def expired_submit(self, db_name):
        self.external_engine("external")
        token = self.api("POST", self.work_path + "/agent-tokens", {"name": "GW3 expired lease"}, (201,))["token"]
        item = self.new_test("GW3 expired submission")
        original = self.draft(item)["script"]
        run_id = self.author(item, "請撰寫合成頁面的標題測試。")
        task = self.claim_mcp(token, str(uuid.uuid4()))
        assert task["runId"] == run_id
        # Advance only this fixture claim's clock, then submit via the normal product endpoint.
        rows = command("docker", "exec", "-i", db_name, "psql", "-At", "-v", "ON_ERROR_STOP=1", "-U", "postgres",
                       "-v", "attempt=" + task["attemptId"], input=b"""
UPDATE external_author_claims SET expires_at=now()-interval '1 second'
WHERE attempt_id=:'attempt' AND state='active';
""")
        assert rows == "UPDATE 1", rows
        bound = {k: task[k] for k in ("runId", "attemptId", "leaseId")}
        late = {**bound, "submitId": str(uuid.uuid4()), "output": {"message": "late", "script": SCRIPT, "requestValidation": False}}
        assert self.mcp_call(token, "task_submit", late, allow_error=True)[1]
        assert self.draft(item)["script"] == original
        until("expired external slot reclaimed",
              lambda: True if self.gateway("GET", f"/admin/resource-pools/{self.pool_id}")["occupied_slots"] == 0 else None)
        self.external_engine("builtin")
        print(json.dumps({"entry": "mcp-expired", "runId": run_id, "attemptId": task["attemptId"],
                          "lateSubmitDenied": True, "draftPreserved": True}), flush=True)

    def drain_external(self, route):
        self.external_engine("external")
        token = self.api("POST", self.work_path + "/agent-tokens", {"name": "GW3 external drain"}, (201,))["token"]
        item = self.new_test("GW3 external cancellation")
        run_id = self.author(item, "請撰寫合成標題測試。")
        task = self.claim_mcp(token,str(uuid.uuid4()))
        assert task["runId"] == run_id
        self.api("PUT", route, {"mode": "draining"})
        self.api("PUT", route, {"mode": "legacy"}, (409,))
        blocked = self.new_test("GW3 external rejected while draining")
        assert self.author(blocked, "請驗證標題。", expected=(409,))["error"]["code"] == "agent_gateway_draining"
        self.api("POST", f"/runs/{run_id}/cancel", {}, (200, 202))
        self.done(run_id,"cancelled")
        bound = {key: task[key] for key in ("runId", "attemptId", "leaseId")}
        assert self.mcp_call(token,"task_heartbeat",bound,allow_error=True)[1]
        late = {**bound, "submitId": str(uuid.uuid4()), "output": {"message": "late", "requestValidation": False}}
        assert self.mcp_call(token, "task_submit", late, allow_error=True)[1]
        assert self.gateway("GET", f"/admin/resource-pools/{self.pool_id}")["occupied_slots"] == 0
        self.api("PUT",route,{"mode":"legacy"})
        print(json.dumps({"entry":"mcp-rollback","cancelledRunId":run_id,"pending":0}),flush=True)

    def wait_for_drained_route(self, route):
        def drained():
            state = self.api("GET", route)
            return state if state["pendingTasks"] == state["pendingBrowserLeases"] == 0 else None

        return until("Whippet Gateway tasks and browser leases settled", drained, 30)

    def drain(self, route, held):
        self.wait_for_drained_route(route)
        item = self.new_test("GW3 cancellation")
        run_id = self.author(item, "請使用 Playwright 撰寫標題測試。 GW3-CANCEL")
        assert held.wait(30), "synthetic provider did not receive cancellable task"
        draining = self.api("PUT", route, {"mode": "draining"})
        assert draining["pendingTasks"] == 1, draining
        self.api("PUT", route, {"mode": "legacy"}, (409,))
        blocked = self.new_test("GW3 rejected while draining")
        assert self.author(blocked, "請驗證標題。", expected=(409,))["error"]["code"] == "agent_gateway_draining"
        self.api("POST", f"/runs/{run_id}/cancel", {}, (200, 202))
        self.done(run_id, "cancelled")
        self.wait_for_drained_route(route)
        self.api("PUT", route, {"mode": "legacy"})
        assert self.gateway("GET", f"/admin/resource-pools/{self.pool_id}")["occupied_slots"] == 0
        after = self.author(blocked, "請驗證合成標題。")
        queued = self.api("GET", f"/runs/{after}")
        assert queued["authorEngine"] == "builtin"
        self.api("POST", f"/runs/{after}/cancel", {}, (200, 202))
        self.done(after, "cancelled")
        print(json.dumps({"entry": "rollback", "cancelledRunId": run_id, "legacyRunId": after, "pending": 0}), flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--server-binary", required=True)
    parser.add_argument("--manager-binary", required=True)
    parser.add_argument("--worker-image", required=True)
    parser.add_argument("--node-direct-image", help="run this Corgi Gateway image isolated from the host-only provider")
    parser.add_argument("--gateway-binary")
    parser.add_argument("--gateway-origin")
    parser.add_argument("--gateway-admin-token-file", type=Path)
    parser.add_argument("--pool-id")
    parser.add_argument("--node-id")
    parser.add_argument("--work-root", type=Path)
    parser.add_argument("--before-author-ready-file", type=Path)
    parser.add_argument("--start-author-file", type=Path)
    parser.add_argument("--external-only",action="store_true")
    parser.add_argument("--company-snapshot", action="store_true", help="use nonempty company Agent skills and Workspace customization")
    args = parser.parse_args()
    if args.node_direct_image and (args.gateway_origin or args.gateway_binary or args.external_only):
        parser.error("--node-direct-image runs a dedicated managed smoke with its own Gateway")
    if bool(args.gateway_origin) != bool(args.gateway_admin_token_file) or not (args.gateway_origin or args.gateway_binary or args.node_direct_image):
        parser.error("supply --node-direct-image, --gateway-binary, or --gateway-origin and --gateway-admin-token-file")
    root = args.work_root or Path(tempfile.mkdtemp(prefix="whippet-gw3-smoke-", dir="/private/tmp" if os.path.isdir("/private/tmp") else None))
    if args.work_root:
        root.mkdir(mode=0o700, parents=True, exist_ok=False)
    print(json.dumps({"logs": str(root)}), flush=True)
    run(args, root)


if __name__ == "__main__":
    main()
