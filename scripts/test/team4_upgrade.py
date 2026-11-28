#!/usr/bin/env python3
"""Run A6 with one real PostgreSQL database across a v15 to v16 Server upgrade."""

import argparse
import base64
from contextlib import ExitStack
import hashlib
from importlib.util import module_from_spec, spec_from_file_location
import json
import os
from pathlib import Path
import secrets
from types import SimpleNamespace
from uuid import UUID, uuid4

from playwright.sync_api import sync_playwright

from wla4_acceptance import load_adm_web


HERE = Path(__file__).resolve().parent


def load_script(filename):
    spec = spec_from_file_location(filename, HERE / filename)
    module = module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def verify_build(builder, directory, components):
    result = json.loads((directory / "build.json").read_text())
    assert result["status"] == "passed", "use a completed frozen build"
    assert result["source"]["mode"] == "commit", "use committed sources for the upgrade test"
    for component in components:
        artifact = result["artifacts"][component]
        path = directory / artifact["path"]
        digest = builder.tree_sha256(path) if component == "web" else builder.file_sha256(path).hex()
        assert digest == artifact["sha256"], f"{component} changed after build"
    return result


def run(args, evidence):
    adm = load_script("adm4-local.py")
    builder = load_script("wla4-build.py")
    web = load_adm_web()
    baseline = verify_build(builder, args.baseline_build, ("server", "manager", "web"))
    upgraded = verify_build(builder, args.build_dir, ("server", "web"))
    assert baseline["artifacts"]["server"]["platform"] == upgraded["artifacts"]["server"]["platform"]
    assert baseline["source"]["baseCommit"] != upgraded["source"]["baseCommit"]
    registry = adm.REPO / "contracts/tools/registry.json"
    assert all((build / "source/contracts/tools/registry.json").read_bytes() == registry.read_bytes()
               for build in (args.baseline_build, args.build_dir)), "author registry changed across the upgrade"
    worker = baseline["artifacts"]["worker"]["imageId"]

    suffix = uuid4().hex[:12]
    network, database, node = (f"whippet-team4-{part}-{suffix}" for part in ("net", "db", "legacy"))
    server_port, web_port = adm.ports()
    api_url, base = f"https://127.0.0.1:{server_port}", f"http://127.0.0.1:{web_port}"
    admin_key, node_token = (secrets.token_urlsafe(32) for _ in range(2))
    env = {key: value for key, value in os.environ.items() if key in {
        "PATH", "HOME", "TMPDIR", "LANG", "LC_ALL", "DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG"
    }}

    def sql(query):
        return adm.docker("exec", database, "psql", "-X", "-At", "-v", "ON_ERROR_STOP=1", "-U", "postgres",
                          "-c", query, check=True).stdout.strip()

    with sync_playwright() as pw, ExitStack() as stack:
        sentinels = [admin_key.encode(), node_token.encode()]
        stack.callback(adm.scan_managed_evidence, args.out, sentinels, embedded_reports=True)
        cert, key, ca = adm.create_team_tls(args.out)
        stack.callback(key.unlink, missing_ok=True)
        adm.docker("network", "create", network, check=True)
        stack.callback(adm.docker, "network", "rm", network, check=True)
        adm.docker("run", "--detach", "--rm", "--pull=never", "--name", database,
                   "--network", network, "--network-alias", "adm-db", "--tmpfs", "/var/lib/postgresql/data",
                   "--env", "POSTGRES_HOST_AUTH_METHOD=trust", args.postgres_image, check=True)
        stack.callback(adm.docker, "stop", database, check=True)
        adm.await_ready(lambda: adm.docker("exec", database, "pg_isready", "-h", "127.0.0.1", "-U", "postgres").returncode == 0,
                        "upgrade PostgreSQL failed readiness")
        master_key = base64.b64encode(secrets.token_bytes(32)).decode()
        intent_key = secrets.token_urlsafe(32)
        sentinels.append(intent_key.encode())
        intent_url = adm.start_intent_fixture(stack, f"whippet-team4-intent-{suffix}", network, worker,
                                              cert, key, env, intent_key)
        server_env = {**env, "PORT": str(server_port), "WHIPPET_ADMIN_TOKEN": admin_key, "MANAGER_TOKEN": node_token,
                      "WHIPPET_PUBLIC_ORIGIN": base, "WHIPPET_SECRET_MASTER_KEY": master_key,
                      "WHIPPET_AUTHOR_INTENT_BASE_URL": "https://adm-intent:8443/v1",
                      "WHIPPET_AUTHOR_INTENT_MODEL": "adm-intent-fixture", "WHIPPET_AUTHOR_INTENT_API_KEY": intent_key}

        def start_server(artifact_dir, version):
            name = f"whippet-team4-{version}-{suffix}"
            flags = SimpleNamespace(server=artifact_dir / "server", postgres_image=args.postgres_image)
            process = adm.container_server(stack, flags, name, network, env, server_env, args.out, team=True,
                                           log_name=f"server-{version}.log")
            adm.wait_http(api_url + "/readyz", process, f"Server ({version})", ca)
            return name

        def start_web(artifact_dir, version):
            web_env = {**env, "WHIPPET_API_PROXY_TARGET": api_url, "NODE_EXTRA_CA_CERTS": str(ca)}
            process = adm.start(stack, ["node", "node_modules/vite/bin/vite.js", "preview", "--host", "127.0.0.1",
                                        "--port", str(web_port), "--strictPort"],
                                web_env, artifact_dir / builder.WEB, args.out / f"web-{version}.log")
            adm.wait_http(base, process, f"Web ({version})")
            return process

        old_server = start_server(args.baseline_build, "before")
        before_schema = sql("SELECT count(*) FROM schema_migrations")
        assert sql("SELECT count(*) FROM schema_migrations WHERE name LIKE '%team%'") == "0"
        origin = adm.start_browser_fixture(stack, f"whippet-team4-upgrade-target-{suffix}", worker)
        adm.seed_a2(database, origin)
        old_web = start_web(args.baseline_build, "before")
        stack.callback(adm.remove_leftover_workers, node)
        manager_env = {**env, "SERVER_URL": api_url, "SERVER_CA_FILE": str(ca), "MANAGER_TOKEN": node_token,
                       "MANAGER_ID": node, "MAX_WORKERS": "2", "WORKER_IMAGE": worker,
                       "WORK_DIR": str(args.out / "manager-work"), "WHIPPET_TOOL_REGISTRY_PATH": str(registry),
                       "WHIPPET_AUTHOR_INTENT_CA_FILE": str(ca), "WHIPPET_AUTHOR_INTENT_BASE_URL": intent_url,
                       "WHIPPET_AUTHOR_INTENT_MODEL": "adm-intent-fixture", "WHIPPET_AUTHOR_INTENT_API_KEY": intent_key}
        manager = adm.start(stack, [str(args.baseline_build / "manager")], manager_env, adm.REPO, args.out / "legacy-manager.log")
        browser = pw.chromium.launch(headless=True, executable_path=args.browser_executable)
        stack.callback(browser.close)
        page = web.login(browser, base, admin_key, "dev-admin")

        def api(method, path, status, data=None):
            return web.api(page, base, method, path, status, data)

        def enqueue(test_suffix):
            return api("POST", f"/api/tests/10000000-0000-4000-8000-00000000000{test_suffix}/runs", 202)["id"]

        def wait_run(run_id, status):
            return web.wait_for(lambda: api("GET", f"/api/runs/{run_id}", 200),
                                lambda run: run["status"] == status, f"legacy Run {status}")

        def claim_author(client, label):
            route, draft = web.author_draft(page, base, adm.WORKSPACE, label)
            run = web.post_author(page, base, route, draft, "請核對測試的預期結果並回覆。")
            task = client.call("task_claim", {"requestId": str(uuid4())})["task"]
            assert task["runId"] == run["id"] and task["state"] == "active"
            return route, {field: task[field] for field in ("runId", "attemptId", "leaseId")}

        def report(run_id):
            response = page.request.get(f"{base}/api/runs/{run_id}/artifacts/report.html")
            assert response.status == 200 and "text/html" in response.headers["content-type"] and len(response.body()) > 100
            return hashlib.sha256(response.body()).hexdigest()

        first = enqueue(1)
        wait_run(first, "succeeded")
        original_report = report(first)
        agent = api("POST", f"/api/workspaces/{adm.WORKSPACE}/agent-tokens", 201, {"name": "Pre-upgrade shared Worker"})
        sentinels.append(agent["token"].encode())
        old_mcp = web.MCP(page.request, base, agent["token"])
        lease = old_mcp.call("browser_session_open", {"requestId": str(uuid4())})
        ids = {"sessionId": lease["sessionId"], "leaseId": lease["leaseId"]}
        web.wait_for(lambda: old_mcp.call("browser_session_status", ids), lambda item: item["state"] == "ready", "old browser lease")

        workspace_path = f"/api/workspaces/{adm.WORKSPACE}"
        workspace = api("GET", workspace_path, 200)
        api("PATCH", workspace_path + "/author-engine", 200,
            {"revision": workspace["revision"], "authorEngine": "external"})
        _, old_claim = claim_author(old_mcp, "TEAM-4 A6 升級前接單")
        inflight = enqueue(2)
        wait_run(inflight, "running")
        run_id = str(UUID(inflight))
        attempt_sql = f"SELECT attempt_id::text || ' ' || manager_id FROM runs WHERE id='{run_id}'"
        attempt, assigned_node = sql(attempt_sql).split()
        assert assigned_node == node
        assert old_mcp.call("task_heartbeat", old_claim)["state"] == "active"
        adm.docker("stop", old_server, check=True)
        start_server(args.build_dir, "after")
        adm.dispose_service(old_web)
        start_web(args.build_dir, "after")
        page.context.close()
        page = web.login(browser, base, admin_key, "dev-admin")

        after_schema = sql("SELECT count(*) FROM schema_migrations")
        assert int(after_schema) > int(before_schema)
        assert sql(f"SELECT count(*) FROM managers WHERE id='{node}'") == "1"
        assert "team" not in wait_run(inflight, "succeeded")
        assert sql(attempt_sql) == f"{attempt} {node}" and manager.poll() is None
        assert report(first) == original_report
        report(inflight)
        current_mcp = web.MCP(page.request, base, agent["token"])
        tools = {tool["name"] for tool in current_mcp.rpc("tools/list", {})["result"]["tools"]}
        assert "task_claim" in tools and not any(name.startswith("team_") for name in tools)
        # v11 interrupts an active external claim when the Server restarts.
        assert "team" not in wait_run(old_claim["runId"], "interrupted")
        assert current_mcp.tool("task_heartbeat", old_claim).get("isError") is True
        late = {**old_claim, "submitId": str(uuid4()), "output": {"message": "TEAM-4 A6 晚到結果", "requestValidation": False}}
        assert current_mcp.tool("task_submit", late).get("isError") is True
        route, author_claim = claim_author(current_mcp, "TEAM-4 A6 升級後接單")
        assert current_mcp.call("task_heartbeat", author_claim)["state"] == "active"
        reply = "TEAM-4 A6 舊版接單已在升級後完成。"
        submit = {**author_claim, "submitId": str(uuid4()), "output": {"message": reply, "requestValidation": False}}
        receipt = current_mcp.call("task_submit", submit)
        assert receipt == {"state": "submitted", "appliedRevision": None, "validationRunId": None}
        assert "team" not in wait_run(author_claim["runId"], "succeeded")
        conversation = api("GET", route + "/conversation", 200)
        assert [item["content"] for item in conversation["messages"]
                if item["role"] == "assistant" and item.get("runId") == author_claim["runId"]] == [reply]
        current_mcp.call("browser_session_close", ids)
        web.wait_for(lambda: current_mcp.call("browser_session_status", ids), lambda item: item["reclaimed"], "old lease reclaim")
        current_mcp.call("team_status", {}, "tool_unavailable")
        new_run = enqueue(1)
        wait_run(new_run, "succeeded")
        assert "team" not in api("GET", f"/api/runs/{new_run}", 200)
        extra_node = f"whippet-team4-new-{suffix}"
        nodes_path = "/api/admin/ai/team/nodes"
        added = api("POST", nodes_path, 201, {"requestId": str(uuid4()), "nodeId": extra_node,
                                             "workspaceIds": [adm.WORKSPACE]})
        sentinels.append(added["access"]["token"].encode())
        assert added["node"]["id"] == extra_node
        assert {item["id"] for item in api("GET", nodes_path, 200)["items"]} == {node, extra_node}
        evidence.update(legacyCommit=baseline["source"]["baseCommit"], upgradeCommit=upgraded["source"]["baseCommit"],
                        beforeMigrations=int(before_schema), afterMigrations=int(after_schema), managerId=node,
                        workerImage=worker, inFlightRun=inflight, sameAttempt=attempt, historicalRun=first,
                        historicalReportSHA256=original_report, legacyLease=ids, newLegacyRun=new_run,
                        legacyInterruptedClaim=old_claim, legacyAuthorClaim=author_claim,
                        legacyTokenSupervisorTool="tool_unavailable", additionalNode=extra_node)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--baseline-build", type=Path, required=True)
    parser.add_argument("--build-dir", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--browser-executable")
    parser.add_argument("--postgres-image", default="postgres:16")
    args = parser.parse_args()
    for field in ("baseline_build", "build_dir", "out"):
        setattr(args, field, getattr(args, field).resolve())
    args.out.mkdir(mode=0o700)
    summary = {"case": "A6", "status": "failed"}
    try:
        run(args, summary)
        summary["status"] = "passed"
    finally:
        (args.out / "team4-upgrade.json").write_text(json.dumps(summary, indent=2) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
