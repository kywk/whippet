#!/usr/bin/env python3
"""Smoke-test Whippet against single-track Corgi through HTTP and MCP."""

import argparse
import base64
from contextlib import ExitStack, closing, contextmanager, suppress
from datetime import datetime
from email.policy import HTTP
import hashlib
from http.client import HTTPConnection, HTTPException
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import re
import secrets
from select import select
import socket
import ssl
import subprocess
import tempfile
import threading
import time
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode, urlsplit
from urllib.request import HTTPCookieProcessor, Request, build_opener, urlopen
import uuid

REPO = Path(__file__).resolve().parents[2]
CORGI_WORKSPACE = "whippet"
CORGI_ADMIN_WORKSPACE = f"/workspaces/{CORGI_WORKSPACE}"
MODEL = "synthetic"
REPLACEMENT_MODEL = "synthetic-next"
EXTERNAL_MODEL = "synthetic-external"
MODEL_PROVIDER_EXTENSION = "com.github.whippet.corgi/model-provider"
AUTHOR_CAPABILITY = "whippet.author"
EXTERNAL_CAPABILITY = "whippet.author.external"
BROWSER_CAPABILITY = "whippet.browser.verify"
COMPANY_HARNESS = "builtin"
COMPANY_DOMAIN = "GW3 company fixture: use the Workspace terminology."
COMPANY_SKILLS = ["test-author", "playwright-authoring", "acceptance-summary", "module-authoring", "usecase-healer"]
TERMINAL = {"succeeded", "failed", "cancelled", "timed_out", "interrupted"}
SCRIPT = """import { test, expect } from '@playwright/test'
test('GW-3 synthetic heading', async ({ page }) => {
  await page.setContent('<h1>GW-3 synthetic heading</h1>')
  await expect(page.getByRole('heading')).toHaveText('GW-3 synthetic heading')
})
"""


def request(origin, method, path, body=None, headers=None, expected=(200,), tls=None, raw=False, opener=None):
    headers = dict(headers or {})
    if body is not None:
        headers["Content-Type"] = "application/json"
    call = Request(origin + path, data=None if body is None else json.dumps(body).encode(), headers=headers, method=method)
    try:
        response = opener.open(call, timeout=20) if opener else urlopen(call, timeout=20, context=tls)
    except HTTPError as error:
        response = error
    with response:
        payload = response.read()
        if response.status not in expected:
            # Keep one-time credentials out of assertion output.
            code = ""
            if response.status >= 400:
                try:
                    code = json.loads(payload)["error"]["code"]
                except (ValueError, KeyError, TypeError):
                    pass
            raise AssertionError(f"{method} {path}: HTTP {response.status} {code}, expected {expected}")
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


def service_env(values):
    host = {key: value for key, value in os.environ.items()
            if key in {"PATH", "HOME", "TMPDIR", "SSL_CERT_FILE", "SSL_CERT_DIR"} or key.startswith("DOCKER_")}
    return {**host, **values}


def service(stack, root, name, executable, values):
    with (root / (name + ".log")).open("wb") as log:
        process = subprocess.Popen([executable], env=service_env(values), cwd=REPO, stdout=log, stderr=subprocess.STDOUT)
    stack.callback(stop, process)
    return process


def http_fixture(stack, cert, key, external_provider_id):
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
            if self.server is provider:
                if self.path == "/v1/models" and self.headers.get("Authorization") == "Bearer " + model_key:
                    self.reply(200, {"data": [{"id": model} for model in (MODEL, REPLACEMENT_MODEL)]})
                else:
                    self.reply(403, {})
                return
            self.reply(200, b"<!doctype html><h1>GW-3 synthetic site</h1>", "text/html; charset=utf-8")

        def do_POST(self):
            data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            if self.server is https and self.path == "/intent/responses":
                text = "allow"
                self.reply(200, {"status": "completed", "output": [{"type": "message", "content": [{"type": "output_text", "text": text}]}]})
                return
            if self.server is not provider or self.headers.get("Authorization") != "Bearer " + model_key:
                self.reply(403, {})
                return
            if self.path == "/mcp":
                self.manager_catalog(data)
                return
            if self.path != "/v1/chat/completions":
                self.reply(404, {})
                return
            calls.append(data)
            rendered = json.dumps(data["messages"])
            tools = {item["function"]["name"] for item in data.get("tools", [])}
            called_tools = {call["function"]["name"] for entry in data["messages"] for call in entry.get("tool_calls", [])}
            if "GW3-HOLD" in rendered:
                held.set()
                if not release_hold.wait(45):
                    self.reply(504, {})
                    return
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

        def manager_catalog(self, data):
            # The external Worker supplies its own output via Whippet MCP.
            if data["method"] == "server/discover":
                result = {
                    "supportedVersions": ["2026-07-28"],
                    "capabilities": {"extensions": {
                        MODEL_PROVIDER_EXTENSION: {"version": 1, "manager_id": external_provider_id},
                    }},
                }
            elif data["method"] == "corgi/models/list" and data["params"]["manager_id"] == external_provider_id:
                result = {"manager_id": external_provider_id, "revision": 1, "models": [EXTERNAL_MODEL]}
            else:
                self.reply(404, {})
                return
            self.reply(200, {"jsonrpc": "2.0", "id": data["id"], "result": {"resultType": "complete", **result}})

    calls = []
    held, release_hold = threading.Event(), threading.Event()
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
    stack.callback(release_hold.set)
    return http.server_port, https.server_port, provider.server_port, model_key, calls, held, release_hold


class CorgiProxy(ThreadingHTTPServer):
    """Observe Whippet's wire traffic to the disposable Corgi process."""

    def __init__(self, stack, upstream_port):
        super().__init__(("127.0.0.1", 0), CorgiProxyHandler)
        self.origin = f"http://127.0.0.1:{self.server_port}"
        self.upstream_port = upstream_port
        self.lock = threading.Lock()
        self.traffic = []
        self.submission_hook = None
        self.upgrade_errors = {}
        self.sockets = set()
        threading.Thread(target=self.serve_forever, daemon=True).start()
        stack.callback(self.server_close)
        stack.callback(self.shutdown)

    def observe(self, **exchange):
        with self.lock:
            self.traffic.append(exchange)

    def exchanges(self, method, path=None, since=0):
        with self.lock:
            return [event for event in self.traffic if event["method"] == method
                    and (path is None or event["path"] == path) and event["started"] >= since]

    def submissions(self, run_id):
        attempts = [event for event in self.exchanges("POST", "/v1/tasks")
                    if event["submission"].get("input") == {"run_id": run_id}
                    or event["submission"].get("idempotency_key") == run_id]
        return sorted(attempts, key=lambda event: event["started"])

    @contextmanager
    def before_next_submission(self, target, action):
        with self.lock:
            self.submission_hook = (target, action)
        try:
            yield
        finally:
            with self.lock:
                self.submission_hook = None

    def prepare_submission(self, submission):
        with self.lock:
            if self.submission_hook and self.submission_hook[0] == submission.get("target"):
                _, change_project_status = self.submission_hook
                self.submission_hook = None
                change_project_status()

    def reject_upgrades(self, errors):
        with self.lock:
            since = time.monotonic()
            self.upgrade_errors.update(errors)
            for connection in self.sockets:
                with suppress(OSError):
                    connection.shutdown(socket.SHUT_RDWR)
        return since

    def wait_for_polls(self, node_ids, since):
        def answered():
            online = {event.get("node") for event in self.exchanges("POST", since=since) if event["status"] == 200}
            return True if set(node_ids) <= online else None

        until("both Whippet nodes receiving Corgi long-poll responses", answered, 30)


class CorgiProxyHandler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    session_path = re.compile(r"/v1/nodes/([^/]+)/sessions/[^/]+/(stream|poll)")
    hop_headers = {"connection", "keep-alive", "proxy-connection", "te", "trailer", "transfer-encoding", "upgrade"}

    def log_message(self, *_):
        pass

    @staticmethod
    def json_object(body):
        try:
            data = json.loads(body)
        except ValueError:
            return {}
        return data if isinstance(data, dict) else {}

    def reply(self, status, headers=(), body=b""):
        self.send_response_only(status)
        for name, value in headers:
            if name.lower() not in self.hop_headers | {"content-length"}:
                self.send_header(name, value)
        if status != 204:
            self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def forward(self):
        with suppress(BrokenPipeError, ConnectionResetError):
            self.exchange()

    do_GET = do_POST = do_DELETE = forward

    def exchange(self):
        path = urlsplit(self.path).path
        session = self.session_path.fullmatch(path)
        started = time.monotonic()
        event = {"method": self.command, "path": path, "started": started}
        if session and session[2] == "stream" and self.headers.get("Upgrade", "").lower() == "websocket":
            self.upgrade(session[1], event)
            return

        request_body = self.rfile.read(int(self.headers.get("Content-Length", "0")))
        submit = self.command == "POST" and path == "/v1/tasks"
        if submit:
            submission = self.json_object(request_body)
            self.server.prepare_submission(submission)
        headers = {name: value for name, value in self.headers.items() if name.lower() not in self.hop_headers}
        try:
            with closing(HTTPConnection("127.0.0.1", self.server.upstream_port, timeout=80)) as upstream:
                upstream.request(self.command, self.path, body=request_body or None, headers=headers)
                response = upstream.getresponse()
                status, response_headers, body = response.status, response.getheaders(), response.read()
                retry_after = response.getheader("Retry-After")
        except (OSError, HTTPException):
            status, response_headers, body, retry_after = 502, (), b"", None

        event.update(status=status, responded=time.monotonic())
        if submit:
            payload = self.json_object(body)
            self.server.observe(**event, submission=submission, code=payload.get("error", {}).get("code"),
                                retry_after=retry_after, task_id=payload.get("task_id"))
        elif self.command == "GET" and re.fullmatch(r"/v1/tasks/[^/]+", path):
            self.server.observe(**event)
        elif self.command == "POST" and session and session[2] == "poll":
            self.server.observe(**event, node=session[1])
        self.reply(status, response_headers, body)

    def upgrade(self, node, event):
        self.close_connection = True
        try:
            with self.server.lock:
                rejected = self.server.upgrade_errors.get(node)
                upstream = None
                if rejected is None:
                    upstream = socket.create_connection(("127.0.0.1", self.server.upstream_port), timeout=10)
                    self.server.sockets.add(upstream)
            if upstream is None:
                self.server.observe(**event, node=node, status=rejected, rejected=True)
                self.reply(rejected)
                return
            with upstream:
                try:
                    upstream.sendall(self.raw_requestline + self.headers.as_bytes(policy=HTTP))
                    with upstream.makefile("rb", buffering=0) as reader:
                        status_line = reader.readline(256)
                    if not status_line:
                        return
                    self.server.observe(**event, node=node, status=int(status_line.split()[1]))
                    self.wfile.write(status_line)
                    peers = {upstream: self.connection, self.connection: upstream}
                    while True:
                        readable, _, _ = select(list(peers), [], [], 75)
                        if not readable:
                            return
                        for source in readable:
                            data = source.recv(65536)
                            if not data:
                                return
                            peers[source].sendall(data)
                finally:
                    with self.server.lock:
                        self.server.sockets.discard(upstream)
        except OSError:
            pass  # An interrupted or rejected upgrade is retried by Whippet.


class Corgi:
    def __init__(self, origin, publisher_token, reviewer_token, bootstrap_token=None):
        self.origin = origin
        self.bootstrap_token = bootstrap_token
        self.publisher, self.publisher_id = self.login(publisher_token)
        self.reviewer, self.reviewer_id = self.login(reviewer_token)
        assert self.publisher_id != self.reviewer_id, "Corgi publication requires two named actors"

    def login(self, token):
        opener = build_opener(HTTPCookieProcessor())

        def login_ready():
            try:
                return request(self.origin, "POST", "/v1/admin/session", {
                    "admin_token": token, "reason": "Synthetic Whippet single-track smoke",
                }, opener=opener)
            except (ConnectionError, URLError):
                return None

        actor = until("Corgi named admin login", login_ready, 30)["actor"]
        assert actor["kind"] == "human" and actor["id"], "Corgi publication requires a named admin session"
        return opener, actor["id"]

    def admin(self, method, path, body=None, expected=(200,)):
        headers = {"Authorization": "Bearer " + self.bootstrap_token} if self.bootstrap_token else None
        return request(self.origin, method, "/v1/admin" + path, body, headers, expected,
                       opener=None if headers else self.publisher)

    def consume(self, token, method, path, body=None, expected=(200,), user="dev-admin"):
        return request(self.origin, method, "/v1" + path, body, {
            "Authorization": "Bearer " + token, "X-Gateway-User-ID": user,
        }, expected)

    def publish(self, project, settings, reason):
        path = "/v1/admin" + project.path + "/publication/drafts"
        draft = request(self.origin, "POST", path, {
            "base_revision": project.revision, "change_reason_code": reason, "settings": settings,
        }, expected=(201,), opener=self.publisher)
        assert draft["author_id"] == self.publisher_id
        path += "/" + draft["draft_id"]
        preflight = request(self.origin, "POST", path + "/preflight", {
            "expected_draft_version": draft["draft_version"],
        }, opener=self.publisher)
        assert not preflight["blocked"] and preflight["approval_required"], preflight
        version = {"expected_draft_version": preflight["draft_version"]}
        denied = request(self.origin, "POST", path + "/approve", version, expected=(403,), opener=self.publisher)
        assert denied["error"]["code"] == "forbidden"
        review = request(self.origin, "POST", path + "/approve", version, opener=self.reviewer)
        assert review["actor_id"] == self.reviewer_id and review["reason_code"] == "approved"
        published = request(self.origin, "POST", path + "/publish", version, opener=self.publisher)
        assert published["published_by"] == self.publisher_id and published["review"]["actor_id"] == self.reviewer_id
        assert published["target"] == project.scope and published["revision"] == project.revision + 1
        project.revision, project.settings = published["revision"], settings
        print(json.dumps({"entry": "corgi-publication", "projectId": project.id, "revision": project.revision,
                          "publisher": self.publisher_id, "reviewer": self.reviewer_id}), flush=True)

    def configure_providers(self, origin, model_key, managed_provider, external_provider):
        for provider_id, kind, suffix, expected_models in (
            (managed_provider, "openai_compatible", "/v1", {MODEL, REPLACEMENT_MODEL}),
            (external_provider, "mcp_manager", "/mcp", {EXTERNAL_MODEL}),
        ):
            path = f"/providers/{provider_id}"
            self.admin("PUT", path, {
                "kind": kind, "name": provider_id, "endpoint": origin + suffix,
                "enabled": True, "expected_version": 0, "credential": model_key,
            })
            synced = self.admin("POST", path + "/sync", {})
            assert synced["available"], (provider_id, synced.get("sync_error_code"))
            models = self.admin("GET", path + "/models")["models"]
            assert {model["model_id"] for model in models if model["enabled"] and model["present"]} == expected_models
            self.admin("PUT", f"{CORGI_ADMIN_WORKSPACE}/provider-grants/{provider_id}", {"enabled": True})

    def register_node(self, node_id, kind, mode, model_route, pool, projects):
        scopes = [project.scope for project in projects]
        issued = self.admin("POST", "/nodes", {
            "id": node_id, "name": node_id, "kind": kind, "mode": mode, "model_route": model_route,
            "pool_id": pool, "capacity": 1, "projects": scopes,
        }, expected=(201,))
        assert issued["node"]["projects"] == scopes and issued["node"]["model_route"] == model_route
        return issued["token"]

    def wait_for_nodes(self, node_ids, transport=None):
        def connected():
            nodes = self.admin("GET", "/nodes")["nodes"]
            online = {node["node_id"]: node for node in nodes if node["connection_state"] == "connected"
                      and node["status"] in {"online", "busy"} and (transport is None or node["transport"] == transport)}
            return online if all(node_id in online for node_id in node_ids) else None

        nodes = until(f"Whippet nodes on Corgi Outbound Sessions ({transport or 'any transport'})", connected, 45)
        for node_id in node_ids:
            capabilities = nodes[node_id].get("agent_resource_capabilities") or {}
            assert capabilities.get("manifest_versions") == [2] and "layered_load" in capabilities.get("runtime_capabilities", []), (
                f"Whippet node {node_id} must advertise Corgi Agent resource manifest v2 and layered_load"
            )


class CorgiProject:
    def __init__(self, project_id):
        self.id = project_id
        self.scope = {"workspace_id": CORGI_WORKSPACE, "project_id": project_id}
        self.path = f"{CORGI_ADMIN_WORKSPACE}/projects/{project_id}"
        self.query = urlencode(self.scope)
        self.primary, self.backup = f"{project_id}-primary", f"{project_id}-backup"
        self.author = {"type": "group", "id": f"{project_id}-authors"}
        self.external = {"type": "agent", "id": f"{project_id}-external"}
        self.browser = {"type": "agent", "id": f"{project_id}-verify"}
        self.revision = 0
        self.settings = None
        self.key = None

    def setup(self, corgi, pool_id, managed_provider, external_provider, tools, company_snapshot):
        policy = {
            "capabilities": [AUTHOR_CAPABILITY, EXTERNAL_CAPABILITY, BROWSER_CAPABILITY],
            "tools": tools, "resource_pools": [pool_id], "model_ids": [MODEL, REPLACEMENT_MODEL, EXTERNAL_MODEL],
            "max_concurrency": 1, "model_request_budget": 200,
        }
        project = corgi.admin("POST", CORGI_ADMIN_WORKSPACE + "/projects", {
            "id": self.id, "name": self.id, "policy": policy, "limits": policy,
        }, expected=(201,))
        assert project["workspace_id"] == CORGI_WORKSPACE and project["id"] == self.id

        pins = {}
        for agent_id, capability, provider_id, model_id, route, budget in (
            (self.primary, AUTHOR_CAPABILITY, managed_provider, MODEL, "gateway", 8),
            (self.backup, AUTHOR_CAPABILITY, managed_provider, REPLACEMENT_MODEL, "gateway", 8),
            *((f"{self.id}-{engine}", AUTHOR_CAPABILITY, managed_provider, REPLACEMENT_MODEL, "gateway", 8)
              for engine in ("vercel", "pi")),
            (self.external["id"], EXTERNAL_CAPABILITY, external_provider, EXTERNAL_MODEL, "external", 0),
            (self.browser["id"], BROWSER_CAPABILITY, managed_provider, MODEL, "gateway", 1),
        ):
            customize = company_snapshot and capability != BROWSER_CAPABILITY
            config = {
                "id": agent_id, "name": capability, "enabled": True, "capability": capability,
                "provider_id": provider_id, "model_id": model_id, "model_route": route, "model_requests": budget,
                "tools": [] if capability == BROWSER_CAPABILITY else tools,
                "pricing": {"kind": "free", "amount_minor": 0, "currency": ""},
            }
            config["harness"] = next((engine for engine in ("vercel", "pi")
                                      if agent_id == f"{self.id}-{engine}"), COMPANY_HARNESS)
            if customize:
                config.update(skills=COMPANY_SKILLS)
            corgi.admin("POST", "/company-agents", config, expected=(201,))
            assignment_path = self.path + "/agents/" + agent_id
            assignment = corgi.admin("PUT", assignment_path, {"allow_project_customization": customize})
            if customize:
                assignment = corgi.admin("PATCH", assignment_path, {
                    "domain_instructions": COMPANY_DOMAIN, "skills": COMPANY_SKILLS,
                })
            pins[agent_id] = {"company_revision": assignment["agent"]["revision"], "assignment_revision": assignment["revision"]}

        corgi.publish(self, {
            "direct_agent_ids": [self.external["id"], self.browser["id"]],
            "groups": {self.author["id"]: {
                "strategy": "ordered",
                "agent_ids": [self.primary, self.backup, f"{self.id}-vercel", f"{self.id}-pi"],
            }},
            "agents": pins,
        }, "smoke-initial")
        self.key = corgi.admin("POST", self.path + "/keys", {
            "name": "Whippet smoke", "environment": "non_prod", "owner_actor_id": corgi.publisher_id,
            "owning_team": CORGI_WORKSPACE,
        }, expected=(201,))
        assert self.key["key"]["environment"] == "non_prod"
        assert {field: self.key["key"][field] for field in self.scope} == self.scope

        catalog = corgi.consume(self.key["token"], "GET", "/targets")
        assert catalog["publication_revision"] == self.revision
        expected = [self.external, self.browser, {**self.author, "strategy": "ordered"}]
        assert len(catalog["targets"]) == len(expected) and all(target in catalog["targets"] for target in expected)

    def route_config(self):
        return {
            "corgiWorkspaceId": CORGI_WORKSPACE, "corgiProjectId": self.id,
            "projectKey": self.key["token"], "keyExpiresAt": self.key["key"]["expires_at"],
            "authorTarget": self.author, "externalTarget": self.external, "browserTarget": self.browser,
        }


def start_corgi(args, stack, root, db_name, port, projects, node_id, external_node_id):
    if args.gateway_origin:
        bootstrap = args.gateway_admin_token_file.read_text().strip() if args.gateway_admin_token_file else None
        corgi = Corgi(args.gateway_origin.rstrip("/"), args.gateway_publisher_token_file.read_text().strip(),
                      args.gateway_reviewer_token_file.read_text().strip(), bootstrap)
        return corgi, None, None

    command("docker", "exec", db_name, "createdb", "-U", "postgres", "gateway")
    # Keep compilation of policy queries out of the fixture's short request deadlines.
    command("docker", "exec", db_name, "psql", "-U", "postgres", "-c", "ALTER DATABASE gateway SET jit = off")
    with (root / "corgi-flyway.log").open("wb") as log:
        subprocess.run([str(args.corgi_root.resolve() / "scripts/flyway.sh"), "migrate"], check=True,
                       env=service_env({"FLYWAY_URL": f"jdbc:postgresql://127.0.0.1:{port}/gateway",
                                        "FLYWAY_USER": "postgres", "FLYWAY_PASSWORD": ""}),
                       stdout=log, stderr=subprocess.STDOUT)
    gateway_port = free_port()
    gateway_addr = f"127.0.0.1:{gateway_port}"
    gateway_origin = "http://" + gateway_addr
    tokens = {actor: secrets.token_urlsafe(48) for actor in ("whippet-smoke-publisher", "whippet-smoke-reviewer")}
    hosts = [(node_id, "gateway", project) for project in projects]
    hosts.append((external_node_id, "external", projects[0]))
    values = {
        "GATEWAY_ADDR": gateway_addr,
        "GATEWAY_DATABASE_URL": f"postgres://postgres@127.0.0.1:{port}/gateway?sslmode=disable",
        "GATEWAY_ENCRYPTION_KEY": base64.b64encode(secrets.token_bytes(32)).decode(),
        # Keep the actual Key bucket empty long enough to observe another Project's submission.
        "GATEWAY_INSTANCE_COUNT": "10",
        "GATEWAY_ADMIN_CONFIG": json.dumps({
            "emergency_tokens": tokens,
            "agent_resource_policy_host_approvals": [{
                **project.scope, "node_id": host_id, "model_route": route, "runtime_capabilities": ["layered_load"],
            } for host_id, route, project in hosts],
        }),
    }
    process = service(stack, root, "gateway", args.gateway_binary, values)
    corgi = Corgi(gateway_origin, tokens["whippet-smoke-publisher"], tokens["whippet-smoke-reviewer"])
    proxy = CorgiProxy(stack, gateway_port)

    def restart():
        nonlocal process
        assert process.poll() is None, "disposable Corgi exited before the restart test"
        stop(process)
        started = time.monotonic()
        process = service(stack, root, "gateway-restart", args.gateway_binary, values)

        def healthy():
            try:
                health = request(gateway_origin, "GET", "/healthz", expected=(200, 503))
                return True if health["status"] == "ok" else None
            except (ConnectionError, URLError):
                return None

        until("disposable Corgi restart", healthy, 20)
        return started

    return corgi, proxy, restart


def run(args, root):
    run_tag = args.run_tag or uuid.uuid4().hex[:12]
    db_name = "whippet-gw3-smoke-" + run_tag
    node_id = args.node_id or "whippet-node-" + run_tag
    external_node_id = "whippet-mcp-node-" + run_tag
    primary, secondary = (CorgiProject(f"whippet-{run_tag}-{suffix}") for suffix in ("a", "b"))
    pool_id = args.pool_id or "gw3-" + run_tag
    managed_provider, external_provider = "smoke-openai-" + run_tag, "smoke-mcp-" + run_tag
    with ExitStack() as stack:
        # Host-side binaries need the database's loopback port. Docker does not
        # publish ports for containers attached only to an internal network.
        compose_override = root / "compose.smoke.yml"
        compose_override.write_text("networks:\n  database:\n    internal: false\n")
        compose = ["docker", "compose", "-p", "whippet-smoke-" + uuid.uuid4().hex,
                   "-f", str(REPO / "deploy/compose.server.yml"), "-f", str(compose_override.resolve())]
        password = secrets.token_urlsafe(32)
        compose_env = service_env({"POSTGRES_USER": "postgres", "POSTGRES_DB": "postgres",
                                   "POSTGRES_PASSWORD": password, "MANAGER_TOKEN": secrets.token_urlsafe(32)})
        stack.callback(subprocess.run, [*compose, "down", "--volumes"], env=compose_env, check=False)
        subprocess.run([*compose, "run", "-d", "--rm", "--name", db_name, "--use-aliases",
                        "-p", "127.0.0.1::5432", "-e", "POSTGRES_HOST_AUTH_METHOD=trust",
                        "-e", "POSTGRES_INITDB_ARGS=--auth-host=trust", "postgres"],
                       env=compose_env, check=True)
        def stop_database():
            # --rm releases the volume asynchronously after docker stop returns.
            subprocess.run(["docker", "stop", "-t", "1", db_name], check=False)
            until("temporary database removal", lambda: None if command(
                "docker", "ps", "-aq", "--filter", "name=^/" + re.escape(db_name) + "$") else True, 20)

        stack.callback(stop_database)
        port = command("docker", "port", db_name, "5432").split(":")[-1]

        def db_ready():
            status = subprocess.run(["docker", "exec", db_name, "pg_isready", "-q", "-h", "127.0.0.1", "-U", "postgres"],
                                    capture_output=True)
            return True if status.returncode == 0 else None

        until("PostgreSQL", db_ready, 30)
        subprocess.run([*compose, "run", "--rm", "--no-deps", "migrate"], env=compose_env, check=True)
        subprocess.run([*compose, "run", "--rm", "--no-deps", "migrate", "validate"], env=compose_env, check=True)
        fixture_counts = ("docker", "exec", db_name, "psql", "-U", "postgres", "-Atc",
                          "SELECT (SELECT count(*) FROM workspaces), (SELECT count(*) FROM tests)")
        assert command(*fixture_counts) == "0|0", "production migration loaded local fixtures"
        subprocess.run([*compose, "run", "--rm", "--no-deps", "seed-local"], env=compose_env, check=True)
        assert command(*fixture_counts) == "1|2", "local Flyway profile did not load its fixtures"
        cert, key = root / "localhost.crt", root / "localhost.key"
        command("openssl", "req", "-x509", "-nodes", "-newkey", "rsa:2048", "-subj", "/CN=127.0.0.1",
                "-addext", "subjectAltName=IP:127.0.0.1", "-days", "1", "-out", str(cert), "-keyout", str(key))
        site_port, intent_port, provider_port, model_key, model_calls, held, release_hold = http_fixture(
            stack, cert, key, external_provider,
        )
        tls = ssl.create_default_context(cafile=str(cert))
        corgi, proxy, restart_corgi = start_corgi(args, stack, root, db_name, port, (primary, secondary), node_id, external_node_id)
        node_ids = (node_id, external_node_id)
        workspace_record = corgi.admin("GET", CORGI_ADMIN_WORKSPACE, expected=(200, 404))
        if workspace_record.get("error", {}).get("code") == "not_found":
            workspace_record = corgi.admin("POST", "/workspaces", {"id": CORGI_WORKSPACE, "name": "Whippet"}, expected=(201,))
        assert workspace_record["id"] == CORGI_WORKSPACE and workspace_record["status"] == "active"
        owns_pool = not args.gateway_origin or not args.pool_id
        if owns_pool:
            corgi.admin("PUT", f"/resource-pools/{pool_id}", {"capacity": 1})
        corgi.configure_providers(f"http://127.0.0.1:{provider_port}", model_key, managed_provider, external_provider)
        registry = json.loads((REPO / "contracts/tools/registry.json").read_text())
        tools = sorted(tool["name"] for tool in registry["tools"])
        for project in (primary, secondary):
            project.setup(corgi, pool_id, managed_provider, external_provider, tools, args.company_snapshot)
        assert primary.key["key"]["lineage_id"] != secondary.key["key"]["lineage_id"]

        managed_token = corgi.register_node(node_id, "manager", "managed", "gateway", pool_id, (primary, secondary))
        # Corgi external Workers are limited to a single Project.
        external_token = corgi.register_node(external_node_id, "worker", "self_managed", "external", pool_id, (primary,))

        manager_token, whippet_admin = secrets.token_urlsafe(48), secrets.token_urlsafe(48)
        api_port = free_port()
        api_origin = f"https://127.0.0.1:{api_port}"
        server_values = {
            "DATABASE_URL": f"postgres://postgres@127.0.0.1:{port}/postgres?sslmode=disable", "MANAGER_TOKEN": manager_token,
            "WHIPPET_ADMIN_TOKEN": whippet_admin, "WHIPPET_BIND_HOST": "127.0.0.1", "PORT": str(api_port),
            "TLS_CERT_FILE": str(cert), "TLS_KEY_FILE": str(key),
            "WHIPPET_SECRET_MASTER_KEY": base64.b64encode(secrets.token_bytes(32)).decode(),
            "ARTIFACT_DIR": str(root / "artifacts"), "WHIPPET_TOOL_REGISTRY_PATH": str(REPO / "contracts/tools/registry.json"),
            "WHIPPET_SKILLS_PATH": str(REPO / "runtimes/worker/skills"),
            "WHIPPET_AGENT_GATEWAY_URL": proxy.origin if proxy else corgi.origin, "WHIPPET_AGENT_GATEWAY_NODE_ID": node_id,
            "WHIPPET_AGENT_GATEWAY_NODE_TOKEN": managed_token, "WHIPPET_AGENT_GATEWAY_MANAGER_ID": node_id,
            "WHIPPET_AGENT_GATEWAY_MODEL_IDS": ",".join((MODEL, REPLACEMENT_MODEL)),
            "WHIPPET_AGENT_GATEWAY_EXTERNAL_NODE_ID": external_node_id, "WHIPPET_AGENT_GATEWAY_EXTERNAL_NODE_TOKEN": external_token,
            "WHIPPET_AGENT_GATEWAY_EXTERNAL_PROVIDER_ID": external_provider, "WHIPPET_AGENT_GATEWAY_EXTERNAL_MODEL_ID": EXTERNAL_MODEL,
        }

        def api(method, path, body=None, expected=(200,), raw=False, *, request_id=None):
            headers = {"X-Whippet-Admin-Token": whippet_admin}
            if request_id:
                headers["Idempotency-Key"] = request_id
            return request(api_origin, method, "/api" + path, body, headers, expected, tls, raw)

        def api_ready():
            try:
                return request(api_origin, "GET", "/readyz", tls=tls)
            except (ConnectionError, URLError):
                return None

        server_process = service(stack, root, "whippet", args.server_binary, server_values)
        until("Whippet", api_ready, 30)

        def restart_whippet():
            nonlocal server_process
            stop(server_process)
            server_process = service(stack, root, "whippet-restart", args.server_binary, server_values)
            until("Whippet restart", api_ready, 30)
            corgi.wait_for_nodes(node_ids)

        def reconnect_corgi():
            restarted = restart_corgi()
            proxy.wait_for_polls(node_ids, restarted)
            corgi.wait_for_nodes(node_ids, "long_poll")
            assert server_process.poll() is None, "Whippet Server stopped during Corgi restart"

        service(stack, root, "manager", args.manager_binary, {
            "SERVER_URL": api_origin, "SERVER_CA_FILE": str(cert), "MANAGER_TOKEN": manager_token,
            "MANAGER_ID": node_id, "WORKER_IMAGE": args.worker_image, "WORK_DIR": str(root / "work"),
            "MAX_WORKERS": "1", "WHIPPET_AGENT_GATEWAY_AUTHOR": "true",
            "WHIPPET_TOOL_REGISTRY_PATH": str(REPO / "contracts/tools/registry.json"),
            "WHIPPET_AUTHOR_INTENT_BASE_URL": f"https://127.0.0.1:{intent_port}/intent",
            "WHIPPET_AUTHOR_INTENT_API_KEY": secrets.token_urlsafe(32), "WHIPPET_AUTHOR_INTENT_MODEL": MODEL,
            "WHIPPET_AUTHOR_INTENT_CA_FILE": str(cert),
        })
        workspace = api("POST", "/workspaces", {"name": "GW-3 primary workspace"}, (201,))["id"]
        other = api("POST", "/workspaces", {"name": "GW-3 isolated workspace"}, (201,))["id"]
        for workspace_id, name in ((workspace, "GW-3 primary workspace"), (other, "GW-3 isolated workspace")):
            configure_workspace(db_name, workspace_id, name, site_port)

        check = Acceptance(api, corgi, api_origin, tls, workspace, other, primary, db_name, model_calls, pool_id, args.company_snapshot)
        other_check = Acceptance(api, corgi, api_origin, tls, other, workspace, secondary, db_name, model_calls, pool_id, args.company_snapshot)
        check.check_project_isolation(other_check)
        check.unconfigured_workspace()
        check.enable_gateway(other_check)
        other_check.enable_gateway(check)
        corgi.wait_for_nodes(node_ids, "websocket" if proxy else None)
        if proxy:
            upgraded = {event.get("node") for event in proxy.exchanges("GET") if event["status"] == 101}
            assert set(node_ids) <= upgraded, "both Outbound Sessions must upgrade through the proxy"
            print(json.dumps({"entry": "node-websocket", "nodeIds": node_ids, "httpStatus": 101}), flush=True)
        ready = {"gatewayOrigin": corgi.origin, "corgiWorkspaceId": CORGI_WORKSPACE, "projectId": primary.id,
                 "otherProjectId": secondary.id, "workspaceId": workspace, "otherWorkspaceId": other,
                 "nodeId": node_id, "poolId": pool_id}
        print(json.dumps({"phase": "ready", **ready}), flush=True)
        if args.before_author_ready_file:
            args.before_author_ready_file.write_text(json.dumps(ready))
        if args.start_author_file:
            until("parent author start signal", lambda: True if args.start_author_file.is_file() else None, 300)

        recover_gateway = None
        if not args.external_only:
            run_id, first = check.managed("builtin", MODEL)
            check.reorder_group(run_id, first)
            for engine in ("vercel", "pi"):
                check.managed(engine, REPLACEMENT_MODEL)
            check.rotate_key(held, release_hold)
            assert server_process.poll() is None, "Whippet Server stopped during key rotation"
            isolated = check.suspend_key(other_check)
            check.check_task_isolation(other_check, first["task"]["task_id"], isolated["task"]["task_id"])
            if proxy:
                check.suspend_project(other_check, proxy, held, release_hold)
                check.rate_limit_key(other_check, proxy)
                upgrade_errors = {node_id: 426, external_node_id: 502}
                fallback_started = proxy.reject_upgrades(upgrade_errors)
                proxy.wait_for_polls(node_ids, fallback_started)
                corgi.wait_for_nodes(node_ids, "long_poll")
                refused = {(event["node"], event["status"]) for event in proxy.exchanges("GET", since=fallback_started)
                           if event.get("rejected")}
                assert set(upgrade_errors.items()) <= refused
                check.managed_long_poll(node_id, held, release_hold)
                print(json.dumps({"entry": "node-long-poll", "rejectedUpgrades": upgrade_errors,
                                  "transport": "long_poll"}), flush=True)
                recover_gateway = reconnect_corgi
            else:
                print(json.dumps({"entry": "corgi-fixture-faults", "skipped": True,
                                  "requires": "--gateway-binary"}), flush=True)

        check.mcp_queue(restart_whippet if args.external_only else None, owns_pool, recover_gateway)
        class UnapprovedSite(BaseHTTPRequestHandler):
            def do_GET(self):
                contacted.set()
                self.send_response(204)
                self.end_headers()

        contacted = threading.Event()
        with ThreadingHTTPServer(("0.0.0.0", 0), UnapprovedSite) as offsite:
            threading.Thread(target=offsite.serve_forever, daemon=True).start()
            try:
                check.mcp(site_port, offsite.server_port)
                assert not contacted.is_set(), "MCP visited an unapproved origin"
            finally:
                offsite.shutdown()
        if args.external_only:
            check.expired_submit()
        print(json.dumps({"phase": "complete", "externalOnly": args.external_only}), flush=True)


def configure_workspace(db_name, workspace, name, site_port):
    # Seed synthetic scope only. Author, validation, publication and browser
    # operations below always use their regular HTTP or MCP entrypoints.
    target = f"http://host.docker.internal:{site_port}"
    config = json.dumps({"name": name, "purpose": "Exercise the Corgi single-track integration",
                         "backgroundSummary": "Synthetic host used by the smoke fixture.",
                         "targets": [{"name": "Synthetic site", "origin": target, "testScope": "guest"}],
                         "dependencies": [], "excludedOrigins": [], "loginRoles": [], "testAccounts": [],
                         "timeoutMs": 15000})
    command("docker", "exec", "-i", db_name, "psql", "-v", "ON_ERROR_STOP=1", "-U", "postgres",
            "-v", "workspace=" + workspace, "-v", "config=" + config, input=b"""
UPDATE workspaces SET lifecycle='active',scope_status='confirmed',authorization_revision=1,
                      canonical_config=:'config'::jsonb WHERE id=:'workspace';
""")


class Acceptance:
    def __init__(self, api, corgi, origin, tls, workspace, other, project, db_name, model_calls, pool_id, company_snapshot):
        self.api, self.corgi, self.origin, self.tls = api, corgi, origin, tls
        self.workspace, self.other, self.project, self.db_name = workspace, other, project, db_name
        self.model_calls, self.pool_id, self.company_snapshot = model_calls, pool_id, company_snapshot
        self.work_path = f"/workspaces/{workspace}"
        self.route = f"/admin/workspaces/{workspace}/agent-gateway"

    def consume(self, method, path, body=None, expected=(200,), user="dev-admin"):
        return self.corgi.consume(self.project.key["token"], method, path, body, expected, user)

    def route_state(self):
        return self.api("GET", self.route)

    def check_route_config(self, state):
        mapping = self.project.route_config()
        assert mapping["projectKey"] not in json.dumps(state) and "projectKey" not in state, "Whippet returned the Project Key"
        for field in ("corgiWorkspaceId", "corgiProjectId", "authorTarget", "externalTarget", "browserTarget"):
            assert state[field] == mapping[field], (field, state[field])
        assert state["keyConfigured"] and state["keyVersion"] > 0 and state["keyExpiresAt"]

    def unconfigured_workspace(self):
        item = self.new_test("Unconfigured Workspace")
        denied = self.author(item, "請驗證標題。", expected=(503,))
        assert denied["error"]["code"] == "gateway_unavailable", denied
        author_runs = command("docker", "exec", self.db_name, "psql", "-U", "postgres", "-Atc",
                              f"SELECT count(*) FROM runs WHERE test_id='{uuid.UUID(item['test'])}' AND kind='author'")
        assert author_runs == "0", "unconfigured author request created a local run"
        # Supply an already-published fixture without invoking AI to create it.
        command("docker", "exec", "-i", self.db_name, "psql", "-U", "postgres", "-v", "ON_ERROR_STOP=1",
                "-v", "test=" + item["test"], "-v", "version=" + str(uuid.uuid4()), "-v", "script=" + SCRIPT,
                input=b"""
BEGIN;
INSERT INTO test_versions(id,test_id,version,script,timeout_ms,workspace_settings,script_origin,description,background_summary)
SELECT :'version', :'test', 1, :'script', 15000, w.settings, 'manual', t.description, 'Local Playwright smoke fixture'
FROM workspaces w JOIN tests t ON t.workspace_id=w.id WHERE t.id=:'test';
UPDATE tests SET published_version_id=:'version' WHERE id=:'test';
COMMIT;
""")
        run = self.api("POST", f"/tests/{item['test']}/runs", {}, (202,))["id"]
        self.done(run)
        assert self.dispatch_row(run) is None
        print(json.dumps({"entry": "unconfigured-workspace", "authorError": "gateway_unavailable",
                          "localRunId": run, "reportSha256": self.report_digest(run)}), flush=True)

    def enable_gateway(self, other):
        mapping = self.project.route_config()
        self.api("PUT", self.route, {**mapping, "projectKey": other.project.key["token"]}, (404,))
        self.check_route_config(self.api("PUT", self.route, mapping))
        self.check_route_config(self.route_state())

    def check_project_isolation(self, other):
        for owner, foreign in ((self, other), (other, self)):
            body = owner.submission(str(uuid.uuid4()), owner.project.author)
            denied = foreign.consume("POST", "/tasks", body, (404,))
            assert denied["error"]["code"] == "not_found"
        body = self.submission(str(uuid.uuid4()), self.project.author)
        override = self.consume("POST", "/tasks", {**body, "model_id": REPLACEMENT_MODEL}, (400,))
        assert override["error"]["code"] == "invalid_request"

    def check_task_isolation(self, other, task_id, other_task_id):
        for owner, foreign, remote_id in ((self, other, task_id), (other, self, other_task_id)):
            path = "/tasks/" + remote_id
            assert owner.consume("GET", path)["task"]["status"] == "succeeded"
            assert foreign.consume("GET", path, expected=(404,))["error"]["code"] == "not_found"
            assert owner.consume("GET", path, expected=(404,), user="dev-qa")["error"]["code"] == "not_found"
        print(json.dumps({"entry": "workspace-isolation", "projectIds": [self.project.id, other.project.id],
                          "taskIds": [task_id, other_task_id], "crossProject": 404, "crossUser": 404}), flush=True)

    @staticmethod
    def submission(run_id, target):
        return {"target": target, "input": {"run_id": run_id}, "idempotency_key": run_id}

    def new_test(self, name):
        test = self.api("POST", self.work_path + "/tests", {"name": name, "description": name}, (201,))["id"]
        session = self.api("POST", f"/tests/{test}/editing-session", {}, (200, 201))["session"]
        return {"test": test, "session": session["id"], "revision": session["draft"]["revision"]}

    def author(self, item, content, workspace=None, expected=(202,)):
        scope = "" if workspace is None else "?workspaceId=" + workspace
        key = str(uuid.uuid4())
        reply = self.api("POST", f"/tests/{item['test']}/messages" + scope, {
            "editingSessionId": item["session"], "revision": item["revision"], "content": content,
        }, expected, request_id=key)
        if 202 not in expected:
            return reply
        assert reply["requestId"] == key

        def dispatched():
            receipt = self.api("GET", f"/workspaces/{self.workspace}/message-requests/{key}")
            assert receipt["requestId"] == key
            if receipt["state"] in ("accepted", "classifying"):
                return None
            assert receipt["state"] == "dispatched" and receipt.get("runId"), (key, receipt.get("reasonCode"))
            return receipt["runId"]

        return until("author dispatch " + key, dispatched)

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

    def dispatch_row(self, run_id):
        safe_id = str(uuid.UUID(run_id))
        row = command("docker", "exec", self.db_name, "psql", "-U", "postgres", "-Atc", f"""
            SELECT row_to_json(dispatch) FROM (
                SELECT workspace_id, corgi_workspace_id, corgi_project_id, task_id, assigned_agent_id,
                       submission, submission_blocked_key, retry_after, retry_after > now() AS backoff_active,
                       last_reason_code, EXTRACT(EPOCH FROM (retry_after - checked_at)) AS backoff_seconds,
                       COALESCE(actor_id, 'whippet-mcp:' || actor_token_id::text) AS actor
                FROM gateway_author_dispatches WHERE run_id='{safe_id}'
            ) AS dispatch
        """)
        return json.loads(row) if row else None

    def wait_task(self, run_id, status):
        def find_task():
            local = self.dispatch_row(run_id)
            if local is None or local["task_id"] is None:
                return None
            assert local["workspace_id"] == self.workspace
            assert local["corgi_workspace_id"] == CORGI_WORKSPACE and local["corgi_project_id"] == self.project.id
            view = self.consume("GET", "/tasks/" + local["task_id"], user=local["actor"])
            task = view["task"]
            assert task["workspace_id"] == CORGI_WORKSPACE and task["project_id"] == self.project.id
            assert task["user_id"] == local["actor"]
            assert task["status"] == status or task["status"] not in TERMINAL, task
            return view if task["status"] == status else None

        return until(f"Corgi task for {run_id} to become {status}", find_task)

    def gateway_task(self, run_id):
        view = self.wait_task(run_id, "succeeded")
        task = view["task"]
        assert task["result_ref"].startswith("whippet:" + run_id + ":")
        events, after = [], 0
        while True:
            batch = self.corgi.admin("GET", f"/audit?{self.project.query}&limit=200&after_id={after}")["events"]
            events.extend(event for event in batch if event.get("task_id") == task["task_id"])
            if len(batch) < 200:
                break
            after = batch[-1]["id"]
        assert any(event["action"] == "task.create" and event["outcome"] == "ok" for event in events), task
        assert all(event["workspace_id"] == CORGI_WORKSPACE and event["project_id"] == self.project.id for event in events)
        return view, events

    def select_harness(self, engine):
        settings = self.project.settings
        group = self.project.author["id"]
        current = settings["groups"][group]["agent_ids"]
        if engine == "builtin":
            agent = next(member for member in current if member in (self.project.primary, self.project.backup))
        else:
            agent = f"{self.project.id}-{engine}"
        if current[0] != agent:
            order = [agent, *(member for member in current if member != agent)]
            self.corgi.publish(self.project, {**settings, "groups": {group: {"strategy": "ordered", "agent_ids": order}}},
                               f"smoke-harness-{engine}")

    def managed_author(self, item, engine, expected_model):
        prompt = "請撰寫 Playwright 測試，驗證合成頁面的標題。 " + engine
        self.author(item, prompt, self.other, (404,))
        counter = len(self.model_calls)
        run_id = self.author(item, prompt)
        self.done(run_id)
        draft = self.draft(item)
        assert draft["script"] == SCRIPT and draft["scriptOrigin"] == "ai", "candidate missing for " + engine
        view, events = self.gateway_task(run_id)
        task, trace = view["task"], view["dispatch"]
        order = self.project.settings["groups"][self.project.author["id"]]["agent_ids"]
        assert trace["target"] == self.project.author and trace["publication_revision"] == self.project.revision
        assert trace["candidate_agent_ids"] == order and task["agent_id"] == order[0]
        attempt = trace["attempts"][-1]
        assert attempt["agent_id"] == order[0] and attempt["model_id"] == expected_model
        assert task["capability"] == AUTHOR_CAPABILITY and task["user_id"] == "dev-admin"

        local = self.dispatch_row(run_id)
        assert local["assigned_agent_id"] == task["agent_id"]
        assert local["submission"] == self.submission(run_id, self.project.author)
        calls = self.model_calls[counter:]
        assert calls and {call["model"] for call in calls} == {expected_model}
        if self.company_snapshot:
            for call in calls:
                system = call["messages"][0]
                assert system["role"] == "system"
                assert all(text in system["content"] for text in (COMPANY_DOMAIN, "# Use Case healer", "Use only explicitly provided tools"))
        assert any(event.get("tool_id") == "update_draft" for event in events), "Gateway grant missing"
        denied = self.consume("GET", "/tasks/" + task["task_id"], expected=(404,), user="dev-qa")
        assert denied["error"]["code"] == "not_found"
        return run_id, draft, view

    def managed(self, engine, expected_model):
        self.select_harness(engine)
        item = self.new_test("GW3 " + engine)
        run_id, draft, view = self.managed_author(item, engine, expected_model)
        task, attempt = view["task"], view["dispatch"]["attempts"][-1]
        before_validation = len(self.model_calls)
        validation = self.validate(item, draft)
        browser, browser_events = self.gateway_task(validation)
        browser_task = browser["task"]
        assert browser_task["agent_id"] == self.project.browser["id"] and browser_task["capability"] == BROWSER_CAPABILITY
        assert browser["dispatch"]["target"] == self.project.browser
        assert not any(event["action"].startswith("model.") for event in browser_events)
        assert len(self.model_calls) == before_validation
        denied_report = self.consume("GET", "/tasks/" + browser_task["task_id"], expected=(404,), user="dev-qa")
        assert denied_report["error"]["code"] == "not_found"
        print(json.dumps({"entry": "browser-verification", "projectId": self.project.id, "agentId": browser_task["agent_id"],
                          "taskId": browser_task["task_id"], "validationRunId": validation,
                          "reportSha256": self.report_digest(validation), "modelCalls": 0, "otherUser": 404}), flush=True)
        version = self.publish(item, draft, validation)
        print(json.dumps({"entry": engine, "projectId": self.project.id, "runId": run_id, "gatewayTaskId": task["task_id"],
                          "agentId": attempt["agent_id"], "modelId": expected_model, "attemptId": attempt["attempt_id"],
                          "validationRunId": validation, "versionId": version}), flush=True)
        return run_id, view

    def reorder_group(self, run_id, original):
        group_id = self.project.author["id"]
        route = self.route_state()
        current = self.project.settings["groups"][group_id]["agent_ids"]
        settings = {**self.project.settings, "groups": {
            group_id: {"strategy": "ordered",
                       "agent_ids": [self.project.backup, *(agent for agent in current if agent != self.project.backup)]},
        }}
        self.corgi.publish(self.project, settings, "smoke-reorder-group")
        catalog = self.consume("GET", "/targets")
        assert catalog["publication_revision"] == self.project.revision
        item = self.new_test("GW3 builtin after Corgi Group reorder")
        _, _, selected = self.managed_author(item, "builtin", REPLACEMENT_MODEL)
        active_route = self.route_state()
        for field in ("corgiWorkspaceId", "corgiProjectId", "authorTarget", "keyVersion"):
            assert active_route[field] == route[field], f"Group reorder changed Whippet {field}"
        task_id = original["task"]["task_id"]
        replay = self.consume("POST", "/tasks", self.submission(run_id, self.project.author), (202,))
        assert replay["task_id"] == task_id
        history = self.consume("GET", "/tasks/" + task_id)
        assert history["task"]["agent_id"] == self.project.primary and history["dispatch"] == original["dispatch"]
        print(json.dumps({"entry": "group-reordered", "groupId": group_id, "revision": self.project.revision,
                          "preservedTaskId": task_id, "newTaskId": selected["task"]["task_id"],
                          "modelId": REPLACEMENT_MODEL, "profileId": "builtin"}), flush=True)

    def set_key_status(self, key, operation):
        result = self.corgi.admin("POST", self.project.path + "/keys/" + key["id"] + "/" + operation, {
            "reason": "Whippet smoke credential check",
        })
        assert result["status"] == {"suspend": "suspended", "resume": "active"}[operation]

    def rotate_key(self, held, release_hold):
        self.select_harness("builtin")
        self.wait_for_pool_release()
        old = self.project.key
        before = self.route_state()
        item = self.new_test("GW3 in-flight key rotation")
        held.clear()
        release_hold.clear()
        run_id = self.author(item, "請撰寫驗證合成標題的 Playwright 測試。 GW3-HOLD")
        try:
            assert held.wait(30), "synthetic provider did not receive the rotation task"
            active = self.wait_task(run_id, "running")["task"]
            rotated = self.corgi.admin("POST", self.project.path + "/keys/" + old["key"]["id"] + "/rotate", {}, expected=(201,))
            assert rotated["key"]["lineage_id"] == old["key"]["lineage_id"]
            assert rotated["key"]["supersedes_key_id"] == old["key"]["id"]
            assert self.consume("GET", "/tasks/" + active["task_id"])["task"]["task_id"] == active["task_id"]
            state = self.api("PUT", self.route, {
                "projectKey": rotated["token"], "keyExpiresAt": rotated["key"]["expires_at"],
            })
            self.project.key = rotated
            self.check_route_config(state)
            assert state["keyVersion"] == before["keyVersion"] + 1
            # Suspend the overlapping old Key to prove Whippet switches its cached client.
            self.set_key_status(old["key"], "suspend")
            try:
                denied = self.corgi.consume(old["token"], "GET", "/tasks/" + active["task_id"], expected=(401,))
                assert denied["error"]["code"] == "credential_suspended"
                release_hold.set()
                self.done(run_id)
                finished, _ = self.gateway_task(run_id)
                assert finished["task"]["task_id"] == active["task_id"]
                assert finished["dispatch"]["attempts"][-1]["attempt_id"] == active["attempt"]["attempt_id"]
                future = self.new_test("GW3 first submission with rotated key")
                next_run = self.author(future, "請撰寫驗證合成標題的 Playwright 測試。")
                self.done(next_run)
                new_task, events = self.gateway_task(next_run)
                assert any(event["action"] == "task.create" and event.get("credential_id") == rotated["key"]["id"]
                           for event in events), "Corgi did not receive the rotated credential"
            finally:
                self.set_key_status(old["key"], "resume")
        finally:
            release_hold.set()
        print(json.dumps({"entry": "key-rotation", "projectId": self.project.id, "keyVersion": state["keyVersion"],
                          "inFlightTaskId": active["task_id"], "newTaskId": new_task["task"]["task_id"]}), flush=True)

    def reauthorize(self, run_id):
        # Restoring the remote service alone cannot unlock a rejected key.
        before = self.route_state()["keyVersion"]
        row = self.dispatch_row(run_id)
        assert row["submission_blocked_key"] == before and row["task_id"] is None
        key = self.project.key
        state = self.api("PUT", self.route, {
            "projectKey": key["token"], "keyExpiresAt": key["key"]["expires_at"],
        })
        assert state["keyVersion"] == before + 1

    def suspend_key(self, other):
        self.wait_for_pool_release()
        key = self.project.key["key"]
        self.set_key_status(key, "suspend")
        try:
            denied = self.consume("GET", "/targets", expected=(401,))
            assert denied["error"]["code"] == "credential_suspended"
            item = self.new_test("GW3 suspended project key")
            run_id = self.author(item, "請撰寫驗證合成標題的 Playwright 測試。")

            def backoff():
                row = self.dispatch_row(run_id)
                state = self.route_state()
                return row if row and row["retry_after"] and state.get("lastHealthErrorCode") == "credential_suspended" else None

            paused = until("credential_suspended health and dispatch backoff", backoff, 30)
            assert paused["backoff_active"] and paused["task_id"] is None
            assert paused["submission"] == self.submission(run_id, self.project.author)
            time.sleep(2)
            assert self.dispatch_row(run_id)["retry_after"] == paused["retry_after"]
            assert self.api("GET", f"/runs/{run_id}")["status"] == "queued"
            _, independent = other.managed("builtin", MODEL)
            assert not other.route_state().get("lastHealthErrorCode")
            assert self.dispatch_row(run_id)["task_id"] is None and self.api("GET", f"/runs/{run_id}")["status"] == "queued"
        finally:
            self.set_key_status(key, "resume")

        self.reauthorize(run_id)
        self.done(run_id)
        completed, _ = self.gateway_task(run_id)
        assert self.dispatch_row(run_id)["submission"] == paused["submission"]
        replay = self.consume("POST", "/tasks", paused["submission"], (202,))
        assert replay["task_id"] == completed["task"]["task_id"]
        until("Workspace Corgi health restored", lambda: True if not self.route_state().get("lastHealthErrorCode") else None)
        print(json.dumps({"entry": "credential-suspended", "projectId": self.project.id, "runId": run_id,
                          "taskId": replay["task_id"], "otherProjectTaskId": independent["task"]["task_id"],
                          "retryAfter": paused["retry_after"], "resumed": True}), flush=True)
        return independent

    @contextmanager
    def hold_author(self, name, held, release_hold):
        self.wait_for_pool_release()
        item = self.new_test(name)
        held.clear()
        release_hold.clear()
        try:
            run_id = self.author(item, "請撰寫合成標題測試。 GW3-HOLD")
            assert held.wait(30), "synthetic provider did not receive the held task"
            yield run_id, self.wait_task(run_id, "running")["task"]
        finally:
            release_hold.set()

    def wait_for_submission(self, run_id):
        def submitted():
            row = self.dispatch_row(run_id)
            return row["task_id"] if row and row["task_id"] else None

        return until("Corgi receipt for Whippet run " + run_id, submitted, 20)

    def check_submission_backoff(self, proxy, run_id, status, code):
        def backoff():
            row = self.dispatch_row(run_id)
            if row and row["last_reason_code"] == code and row["retry_after"] and self.route_state().get("lastHealthErrorCode") == code:
                return row
            return None

        paused = until(f"{code} health and dispatch backoff", backoff, 20)
        attempts = proxy.submissions(run_id)
        assert attempts, f"no Whippet submission reached Corgi for {code}"
        rejected = attempts[0]
        assert (rejected["status"], rejected["code"]) == (status, code)
        assert rejected["submission"] == paused["submission"] == self.submission(run_id, self.project.author)
        assert paused["backoff_active"]
        self.check_unsent_run(proxy, run_id, paused)
        return paused, rejected

    def check_unsent_run(self, proxy, run_id, paused):
        row = self.dispatch_row(run_id)
        assert row["task_id"] is None and row["retry_after"] == paused["retry_after"]
        assert self.api("GET", f"/runs/{run_id}")["status"] == "queued"
        assert len(proxy.submissions(run_id)) == 1, "Whippet retried a submission during its backoff"

    def check_resubmitted(self, proxy, run_id, paused, rejected, retry_seconds):
        self.done(run_id)
        completed, _ = self.gateway_task(run_id)
        task_id = completed["task"]["task_id"]
        attempts = proxy.submissions(run_id)
        assert len(attempts) >= 2 and attempts[1]["started"] >= rejected["responded"] + retry_seconds
        assert all(event["submission"] == paused["submission"] for event in attempts)
        assert {event["task_id"] for event in attempts if event["status"] == 202} == {task_id}
        assert self.dispatch_row(run_id)["submission"] == paused["submission"]
        assert self.consume("POST", "/tasks", paused["submission"], (202,))["task_id"] == task_id
        until("Workspace Corgi health restored", lambda: True if not self.route_state().get("lastHealthErrorCode") else None)
        return task_id

    def suspend_project(self, other, proxy, held, release_hold):
        new = self.new_test("GW3 paused Project submission")
        blocked = self.new_test("GW3 new submission during Project A backoff")
        independent = other.new_test("GW3 Project B during Project A suspension")
        path = self.project.path + "/status"

        def set_status(status):
            project = self.corgi.admin("PUT", path, {"status": status, "reason": "Whippet smoke Project check"})
            assert project["status"] == status

        with self.hold_author("GW3 in-flight Project suspension", held, release_hold) as (old_run, active):
            try:
                # A suspended Project loses its /targets entries. Suspend at the
                # submission boundary after Whippet has completed the real preflight.
                with proxy.before_next_submission(self.project.author, lambda: set_status("suspended")):
                    run_id = self.author(new, "請撰寫合成標題測試。")
                    paused, rejected = self.check_submission_backoff(proxy, run_id, 403, "project_suspended")
                assert paused["backoff_seconds"] >= 60
                denied = self.author(blocked, "請撰寫合成標題測試。", expected=(503,))
                assert denied["error"]["code"] == "gateway_unavailable"
                other_run = other.author(independent, "請撰寫合成標題測試。")
                other_task = other.wait_for_submission(other_run)
                time.sleep(2)
                self.check_unsent_run(proxy, run_id, paused)
                release_hold.set()
                self.done(old_run)
                finished, _ = self.gateway_task(old_run)
                assert finished["task"]["task_id"] == active["task_id"]
                assert finished["dispatch"]["attempts"][-1]["attempt_id"] == active["attempt"]["attempt_id"]
                lookups = proxy.exchanges("GET", "/v1/tasks/" + active["task_id"], since=rejected["responded"])
                assert any(event["status"] == 200 for event in lookups), "Whippet stopped Lookup of the admitted task"
                assert self.route_state()["lastHealthErrorCode"] == "project_suspended"
                assert command("docker", "exec", self.db_name, "psql", "-U", "postgres", "-Atc",
                               f"SELECT count(*) FROM runs WHERE test_id='{uuid.UUID(blocked['test'])}'") == "0"
                assert not other.route_state().get("lastHealthErrorCode")
            finally:
                set_status("active")

        self.check_independent_task(other, other_run, other_task)
        until("Project suspension window", lambda: None if self.dispatch_row(run_id)["backoff_active"] else True)
        self.check_unsent_run(proxy, run_id, paused)
        self.reauthorize(run_id)
        task_id = self.check_resubmitted(proxy, run_id, paused, rejected, 60)
        resumed_run = self.author(blocked, "請撰寫合成標題測試。")
        self.done(resumed_run)
        resumed, _ = self.gateway_task(resumed_run)
        print(json.dumps({"entry": "project-suspended", "httpStatus": 403, "runId": run_id, "taskId": task_id,
                          "lookupTaskId": active["task_id"], "otherProjectTaskId": other_task,
                          "blockedHttpStatus": 503, "resumedTaskId": resumed["task"]["task_id"],
                          "retryAfter": paused["retry_after"], "resumed": True}), flush=True)

    def rate_limit_key(self, other, proxy):
        self.wait_for_pool_release()
        new = self.new_test("GW3 rate-limited submission")
        independent = other.new_test("GW3 Project B during Project A rate limit")
        key = self.project.key["key"]
        path = self.project.path + "/keys/" + key["id"]
        # Corgi spends the only token on Whippet's first GET /targets preflight.
        limited = self.corgi.admin("PATCH", path, {"rate_limit_rps": 1})
        try:
            assert limited["rate_limit_rps"] == 1
            run_id = self.author(new, "請撰寫合成標題測試。")
            paused, rejected = self.check_submission_backoff(proxy, run_id, 429, "rate_limited")
            retry = rejected["retry_after"]
            assert retry and re.fullmatch(r"[1-9][0-9]*", retry), "Corgi 429 omitted Retry-After seconds"
            retry_seconds = int(retry)
            assert retry_seconds > 5, "fixture Retry-After must exceed the default backoff"
            assert paused["backoff_seconds"] == retry_seconds, "Whippet did not persist the supplied Retry-After"
            other_run = other.author(independent, "請撰寫合成標題測試。")
            other_task = other.wait_for_submission(other_run)
            self.check_unsent_run(proxy, run_id, paused)
        finally:
            restored = self.corgi.admin("PATCH", path, {"rate_limit_rps": key["rate_limit_rps"]})
            assert restored["rate_limit_rps"] == key["rate_limit_rps"]

        self.check_independent_task(other, other_run, other_task)
        task_id = self.check_resubmitted(proxy, run_id, paused, rejected, retry_seconds)
        print(json.dumps({"entry": "rate-limited", "httpStatus": 429, "runId": run_id, "taskId": task_id,
                          "otherProjectTaskId": other_task, "retryAfterSeconds": retry_seconds, "resumed": True}), flush=True)

    @staticmethod
    def check_independent_task(other, run_id, task_id):
        other.done(run_id)
        view, _ = other.gateway_task(run_id)
        assert view["task"]["task_id"] == task_id and not other.route_state().get("lastHealthErrorCode")

    @staticmethod
    def lease_identity(task):
        lease = task["attempt"]
        return task["task_id"], lease["node_id"], lease["attempt_id"], lease["lease_version"]

    def wait_for_lease_renewal(self, task):
        expires = datetime.fromisoformat(task["attempt"]["expires_at"].replace("Z", "+00:00"))

        def renewed():
            current = self.consume("GET", "/tasks/" + task["task_id"], user=task["user_id"])["task"]
            assert current["status"] == "running" and self.lease_identity(current) == self.lease_identity(task)
            renewed_until = datetime.fromisoformat(current["attempt"]["expires_at"].replace("Z", "+00:00"))
            return current if renewed_until > expires else None

        return until("Corgi lease renewal through the node session", renewed, 20)

    def managed_long_poll(self, node_id, held, release_hold):
        with self.hold_author("GW3 managed long-poll lease", held, release_hold) as (run_id, active):
            assert active["attempt"]["node_id"] == node_id and self.pool_occupancy() == 1
            renewed = self.wait_for_lease_renewal(active)
        self.done(run_id)
        completed, _ = self.gateway_task(run_id)
        assert self.lease_identity(completed["task"]) == self.lease_identity(active)
        self.wait_for_pool_release()
        print(json.dumps({"entry": "managed-long-poll", "nodeId": node_id, "taskId": active["task_id"],
                          "attemptId": active["attempt"]["attempt_id"], "renewedUntil": renewed["attempt"]["expires_at"]}), flush=True)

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

    def select_author_target(self, external):
        config = self.project.route_config()
        if external:
            config["authorTarget"] = None
        self.api("PUT", self.route, config)

    def claim_mcp(self, token, request_id):
        return until("MCP claim assignment", lambda: self.mcp_call(token, "task_claim", {"requestId": request_id})[0].get("task"), 25)

    def check_company_claim(self, task, primary):
        if not self.company_snapshot:
            return
        bundle = task["contextBundle"]
        author = bundle["author"]
        assert author["companyAgent"] == {
            "id": self.project.external["id"], "harness": COMPANY_HARNESS, "domainInstructions": COMPANY_DOMAIN,
        }
        expected = ["test-author", "playwright-authoring", "usecase-healer"] if primary == "test-author" else [primary, "usecase-healer"]
        assert [pin["id"] for pin in author["skills"]] == expected and "skillFiles" not in author
        for pin in author["skills"]:
            contents = bundle["skillContents"][pin["id"]]
            assert hashlib.sha256(contents["main"].encode()).hexdigest() == pin["sha256"]
            assert {name: hashlib.sha256(value.encode()).hexdigest() for name, value in contents["references"].items()} == pin["referenceHashes"]

    def mcp_queue(self, restart, test_pool_limits, recover_gateway=None):
        self.select_author_target(external=True)
        token = self.api("POST", self.work_path + "/agent-tokens", {"name": "GW3 external queue"}, (201,))["token"]
        request_id = str(uuid.uuid4())
        item = self.new_test("GW3 external without browser")
        if test_pool_limits:
            self.corgi.admin("PUT", f"/resource-pools/{self.pool_id}", {"capacity": 0})
        try:
            run_id = self.author(item, "請撰寫合成頁面的 Playwright 標題測試。")
            if test_pool_limits:
                queued, _ = self.mcp_call(token, "task_claim", {"requestId": request_id})
                assert queued.get("task") is None and self.api("GET", f"/runs/{run_id}")["status"] == "queued"
                pending = self.wait_task(run_id, "queued")["task"]
                assert pending["capability"] == EXTERNAL_CAPABILITY
        finally:
            if test_pool_limits:
                self.corgi.admin("PUT", f"/resource-pools/{self.pool_id}", {"capacity": 1})
        task = self.claim_mcp(token, request_id)
        assert task["runId"] == run_id
        self.check_company_claim(task, "test-author")
        bound = {key: task[key] for key in ("runId", "attemptId", "leaseId")}
        assert self.pool_occupancy() == 1
        if restart:
            restart()
        if recover_gateway:
            active = self.wait_task(run_id, "running")["task"]
            self.mcp_call(token, "task_heartbeat", bound)
            recover_gateway()
            restored = self.wait_task(run_id, "running")["task"]
            assert self.lease_identity(restored) == self.lease_identity(active)
            assert self.pool_occupancy() == 1
            renewed = self.wait_for_lease_renewal(restored)
        if restart or recover_gateway or self.company_snapshot:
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
        view, events = self.gateway_task(run_id)
        task = view["task"]
        assert task["capability"] == EXTERNAL_CAPABILITY and any(event.get("tool_id") == "read_draft" for event in events)
        assert view["dispatch"]["target"] == self.project.external and task["agent_id"] == self.project.external["id"]
        self.validate(item, self.draft(item))
        self.select_author_target(external=False)
        if recover_gateway:
            assert len(view["dispatch"]["attempts"]) == 1 and self.lease_identity(task) == self.lease_identity(active)
            self.wait_for_pool_release()
            print(json.dumps({"entry": "corgi-restart", "taskId": task["task_id"], "attemptId": active["attempt"]["attempt_id"],
                              "leaseVersion": active["attempt"]["lease_version"], "mcpLeaseId": bound["leaseId"],
                              "renewedUntil": renewed["attempt"]["expires_at"], "poolOccupiedAfter": 0}), flush=True)
        print(json.dumps({"entry": "mcp-no-browser", "runId": run_id, "gatewayTaskId": task["task_id"], "poolZeroDenied": test_pool_limits,
                          "restartReplayed": bool(restart)}), flush=True)

    def mcp(self, site_port, offsite_port):
        call = self.mcp_call
        request_id = lambda: str(uuid.uuid4())
        token = self.api("POST", self.work_path + "/agent-tokens", {"name": "GW3 scope"}, (201,))["token"]
        other = self.api("POST", f"/workspaces/{self.other}/agent-tokens", {"name": "Other scope"}, (201,))["token"]
        foreign = self.api("POST", self.work_path + "/agent-tokens", {"name": "GW3 second token"}, (201,))["token"]
        lease, _ = call(token, "browser_session_open", {"requestId": request_id()})
        ids = {k: lease[k] for k in ("sessionId", "leaseId")}
        def browser_state(target):
            actual, _ = call(token, "browser_session_status", ids)
            return actual if actual["state"] == target else None
        until("interactive browser ready", lambda: browser_state("ready"), 20)
        occupied = self.pool_occupancy()
        assert occupied == 1
        assert call(other, "browser_session_status", ids, allow_error=True)[1]
        assert call(foreign, "browser_session_status", ids, allow_error=True)[1]
        snap, _ = call(token, "browser_navigate", {"url": f"http://host.docker.internal:{site_port}"}, metadata={**ids, "callId": request_id()})
        assert "GW-3 synthetic site" in json.dumps(snap), snap
        denied, failed = call(token, "browser_navigate", {"url": f"http://host.docker.internal:{offsite_port}"},
                              allow_error=True, metadata={**ids, "callId": request_id()})
        # The session boundary hides browser errors. Check zero requests at
        # the unapproved origin and confirm that this lease still works.
        assert failed and denied.get("error") == "tool_unavailable", denied
        assert browser_state("ready")
        call(token, "browser_session_close", ids)
        until("interactive browser reclaimed", lambda: browser_state("closed"))
        self.wait_for_pool_release()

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
        module_task, _ = self.gateway_task(task["runId"])
        assert module_task["dispatch"]["target"] == self.project.external
        interactive_item = {"test": interactive["testId"], "session": interactive["editingSessionId"]}
        self.validate(interactive_item, self.draft(interactive_item))
        print(json.dumps({"entry": "mcp-interactive", "sessionId": ids["sessionId"], "runId": task["runId"], "crossTokenDenied": True,
                          "offsiteDenied": True, "gatewayPoolOccupied": occupied, "browserReclaimed": True}), flush=True)

        self.select_author_target(external=True)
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
        assert call(foreign, "task_heartbeat", bound, allow_error=True)[1]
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
        assert self.pool_occupancy() == 1
        submit = {**bound, "submitId": request_id(), "output": {"message": "提供合成標題測試。", "script": SCRIPT, "requestValidation": True}}
        assert call(other, "task_submit", {**submit, "submitId": request_id()}, allow_error=True)[1]
        assert call(token, "task_tool_call", {**bound, "callId": request_id(), "name": "publish",
                                              "arguments": {}}, allow_error=True)[1]
        assert command("docker", "exec", self.db_name, "psql", "-U", "postgres", "-Atc",
                       f"SELECT count(*) FROM test_versions WHERE test_id='{uuid.UUID(item['test'])}'") == "0"

        def submit_after_cleanup():
            result, failed = call(token, "task_submit", submit, allow_error=True)
            if failed:
                assert result.get("error") == "busy", result
                return None
            return result
        until("claim browser reclaimed and candidate accepted", submit_after_cleanup)
        self.done(run_id)
        claimed, _ = self.gateway_task(run_id)
        assert claimed["dispatch"]["target"] == self.project.external
        validation = self.validate(item, self.draft(item))
        self.select_author_target(external=False)
        print(json.dumps({"entry": "mcp-claim", "runId": run_id, "attemptId": task["attemptId"],
                          "validationRunId": validation, "crossTokenDenied": True, "crossWorkspaceSubmitDenied": True,
                          "publishDenied": True, "browserReclaimed": True}), flush=True)

    def expired_submit(self):
        self.select_author_target(external=True)
        token = self.api("POST", self.work_path + "/agent-tokens", {"name": "GW3 expired lease"}, (201,))["token"]
        item = self.new_test("GW3 expired submission")
        original = self.draft(item)["script"]
        run_id = self.author(item, "請撰寫合成頁面的標題測試。")
        task = self.claim_mcp(token, str(uuid.uuid4()))
        assert task["runId"] == run_id
        # Advance only this fixture claim's clock, then submit via the normal product endpoint.
        rows = command("docker", "exec", "-i", self.db_name, "psql", "-At", "-v", "ON_ERROR_STOP=1", "-U", "postgres",
                       "-v", "attempt=" + task["attemptId"], input=b"""
UPDATE external_author_claims SET expires_at=now()-interval '1 second'
WHERE attempt_id=:'attempt' AND state='active';
""")
        assert rows == "UPDATE 1", rows
        bound = {k: task[k] for k in ("runId", "attemptId", "leaseId")}
        late = {**bound, "submitId": str(uuid.uuid4()), "output": {"message": "late", "script": SCRIPT, "requestValidation": False}}
        assert self.mcp_call(token, "task_submit", late, allow_error=True)[1]
        assert self.draft(item)["script"] == original
        self.wait_for_pool_release()
        self.select_author_target(external=False)
        print(json.dumps({"entry": "mcp-expired", "runId": run_id, "attemptId": task["attemptId"],
                          "lateSubmitDenied": True, "draftPreserved": True}), flush=True)

    def pool_occupancy(self):
        return self.corgi.admin("GET", f"/resource-pools/{self.pool_id}")["occupied_slots"]

    def wait_for_pool_release(self):
        # The author slot can be free while its automatic validation is still
        # queued locally. Do not apply the next fault to that earlier Run.
        workspace = str(uuid.UUID(self.workspace))

        def drained():
            pending = command("docker", "exec", self.db_name, "psql", "-U", "postgres", "-Atc", f"""
                SELECT EXISTS (
                    SELECT FROM runs r LEFT JOIN gateway_author_dispatches d ON r.id=d.run_id
                    WHERE r.workspace_id='{workspace}' AND (r.status IN
                        ('queued','dispatched','running','collecting','cancelling')
                        OR NOT r.slot_released OR (d.run_id IS NOT NULL AND d.settled_at IS NULL))
                )
            """)
            return True if pending == "f" and self.pool_occupancy() == 0 else None

        until("Whippet dispatch settlement and Gateway slot reclamation", drained)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--server-binary", required=True)
    parser.add_argument("--manager-binary", required=True)
    parser.add_argument("--worker-image", required=True)
    gateway = parser.add_mutually_exclusive_group(required=True)
    gateway.add_argument("--gateway-binary", help="single-track Corgi binary to start against a disposable database")
    gateway.add_argument("--gateway-origin", help="origin of a preconfigured scratch Corgi reachable on the fixture host")
    parser.add_argument("--corgi-root", type=Path, default=Path.home() / "workspace" / "corgi",
                        help="matching Corgi checkout for Flyway when starting --gateway-binary")
    parser.add_argument("--gateway-admin-token-file", type=Path, help="optional bootstrap credential for --gateway-origin setup")
    parser.add_argument("--gateway-publisher-token-file", type=Path, help="named Corgi publisher credential for --gateway-origin")
    parser.add_argument("--gateway-reviewer-token-file", type=Path, help="distinct named Corgi reviewer credential for --gateway-origin")
    parser.add_argument("--run-tag", help="fixture ID suffix for preapproving exact Corgi Project and node scopes")
    parser.add_argument("--pool-id")
    parser.add_argument("--node-id")
    parser.add_argument("--work-root", type=Path)
    parser.add_argument("--before-author-ready-file", type=Path)
    parser.add_argument("--start-author-file", type=Path)
    parser.add_argument("--external-only", action="store_true", help="focus on MCP and replay an external claim across a Whippet restart")
    parser.add_argument("--company-snapshot", action="store_true", help="use company Agent skills and Project Agent customization")
    args = parser.parse_args()
    if args.gateway_origin and not all((args.gateway_publisher_token_file, args.gateway_reviewer_token_file, args.run_tag)):
        parser.error("--gateway-origin requires --gateway-publisher-token-file, --gateway-reviewer-token-file and --run-tag")
    if args.gateway_binary and any((args.gateway_admin_token_file, args.gateway_publisher_token_file, args.gateway_reviewer_token_file)):
        parser.error("Gateway credential files are used with --gateway-origin")
    if args.run_tag is not None and not re.fullmatch(r"[a-z0-9][a-z0-9-]{0,39}", args.run_tag):
        parser.error("--run-tag must be 1–40 lowercase letters, digits or hyphens and start with a letter or digit")
    root = args.work_root or Path(tempfile.mkdtemp(prefix="whippet-gw3-smoke-", dir="/private/tmp" if os.path.isdir("/private/tmp") else None))
    if args.work_root:
        root.mkdir(mode=0o700, parents=True, exist_ok=False)
    print(json.dumps({"logs": str(root)}), flush=True)
    run(args, root)


if __name__ == "__main__":
    main()
