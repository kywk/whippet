"""Exercise the built admin browser against an isolated Gateway HTTP v1 service."""

import argparse
import os
from pathlib import Path
import re
from uuid import uuid4

from playwright.sync_api import Error as PlaywrightError, expect, sync_playwright


def run(browser, url, admin_token, screenshots):
    project_id = f"ui-smoke-{uuid4().hex[:10]}"
    node_id = f"{project_id}-worker"
    model_secret = f"synthetic-{uuid4().hex}"
    context = browser.new_context(viewport={"width": 1260, "height": 900})
    context.set_default_timeout(9000)
    page = context.new_page()
    runtime = browser.new_context().request
    browser_requests = []
    errors = []

    def check_browser_request(request):
        if "/v1/" in request.url:
            browser_requests.append(request)

    page.on("request", check_browser_request)
    page.on("pageerror", lambda error: errors.append(error))

    def button(name):
        return page.get_by_role("button", name=name, exact=True)

    def link(name):
        return page.get_by_role("link", name=name, exact=True)

    def form(name):
        return page.get_by_role("form", name=name, exact=True)

    def issue_token(trigger, path):
        with page.expect_response(lambda response: response.url.endswith(path) and response.request.method == "POST") as result:
            trigger.click()
        assert result.value.status == 201, f"Expected one-time issuance, got HTTP {result.value.status}"
        payload = result.value.json()
        if page.locator(".admin-token-value").text_content() != payload["token"]:
            raise AssertionError("Issued credential did not match the one-time display")
        button("關閉憑證").click()
        expect(page.locator(".admin-token-value")).to_have_count(0)
        return payload

    def call(method, path, token=None, body=None, *, status=200):
        headers = {"Authorization": f"Bearer {token}", "X-Gateway-User-ID": "ui-smoke-user"} if token else {}
        try:
            response = runtime.fetch(f"{url}/v1{path}", method=method, data=body, headers=headers)
        except PlaywrightError:
            raise RuntimeError(f"Unable to reach {method} {path}") from None
        assert response.status == status, f"{method} {path}: expected {status}, got {response.status}"
        return response

    call("GET", "/admin/projects", status=401)
    page.goto(url)
    expect(page.get_by_role("heading", name="登入 Agent Gateway")).to_be_visible()
    page.get_by_label("管理權杖").fill("invalid-synthetic-login")
    button("登入管理台").click()
    expect(page.get_by_role("alert")).to_contain_text("管理身分無效")
    try:
        page.get_by_label("管理權杖").fill(admin_token)
    except PlaywrightError:
        raise RuntimeError("Unable to enter the isolated admin token") from None
    with page.expect_response(lambda response: response.url.endswith("/admin/session") and response.request.method == "POST") as session:
        button("登入管理台").click()
    assert session.value.status == 200, f"Login returned HTTP {session.value.status}"
    cookie = next(item for item in context.cookies() if item["name"] == "gateway_admin_session")
    assert cookie["httpOnly"] and cookie["sameSite"] == "Strict" and cookie["path"] == "/v1/admin"

    button("新增 Project").click()
    create = form("Project 基本資料")
    create.get_by_label("Project ID").fill(project_id)
    create.get_by_label("名稱").fill(project_id)
    create.get_by_role("button", name="建立 Project").click()
    expect(page.get_by_role("heading", name=project_id, exact=True)).to_be_visible()

    button("綁定 Workspace").click()
    workspace = form("綁定新 Workspace")
    workspace.get_by_label("Workspace ID").fill("qa")
    workspace.get_by_label("名稱").fill("驗測 Workspace")
    workspace.get_by_role("button", name="儲存 Workspace").click()
    expect(page.get_by_text("已儲存 Workspace「驗測 Workspace」。")).to_be_visible()

    link("政策與配額").click()
    for section in ("平台上限", "啟用政策"):
        for label, value in {
            "Workspace ID": "qa", "能力": "summarize", "資源池 ID": project_id,
            "模型 ID": "sample-model", "併行上限": "1", "模型請求額度": "2",
        }.items():
            page.get_by_label(f"{section} · {label}").fill(value)
    button("儲存政策").click()
    expect(page.get_by_role("status").filter(has_text="已儲存政策版本 2")).to_be_visible()
    if screenshots:
        page.screenshot(path=screenshots / "gateway-policy.png", full_page=True)

    link("模型").click()
    button("新增模型").click()
    model = form("新增模型設定")
    model.get_by_label("模型 ID").fill("sample-model")
    model.get_by_role("textbox", name="名稱", exact=True).fill("Sample Model")
    model.get_by_label("供應商模型名稱").fill("sample")
    model.get_by_label("Chat Completions URL").fill("https://example.invalid/v1/chat/completions")
    model.get_by_label("供應商憑證").fill(model_secret)
    model.get_by_role("button", name="儲存模型").click()
    expect(page.get_by_role("row").filter(has_text="Sample Model")).to_contain_text("已設定")

    link("API Keys").click()
    button("核發 Key").click()
    issue = form("核發 API Key")
    issue.get_by_label("名稱").fill("Smoke consumer")
    issue.get_by_role("checkbox", name=re.compile("驗測 Workspace")).check()
    keys_path = f"/admin/projects/{project_id}/keys"
    old = issue_token(issue.get_by_role("button", name="核發", exact=True), keys_path)
    button("輪替 Smoke consumer").click()
    current = issue_token(button("確認輪替"), f"{keys_path}/{old['key']['id']}/rotate")
    assert old["key"]["id"] != current["key"]["id"]
    old_row = page.get_by_role("row").filter(has_text=old["key"]["id"])
    old_row.get_by_role("button", name="撤銷 Smoke consumer").click()
    button("確認撤銷").click()
    expect(old_row).to_contain_text("已撤銷")
    call("GET", "/agents?workspace_id=qa", old["token"], status=401)
    call("GET", "/admin/projects", current["token"], status=403)
    page.reload()
    expect(page.get_by_role("heading", name="API Keys", exact=True)).to_be_visible()
    assert page.locator(".admin-token-value").count() == 0

    link("執行節點").click()
    button("登錄節點").click()
    node = form("新增節點設定")
    node.get_by_label("節點 ID").fill(node_id)
    node.get_by_label("名稱").fill(node_id)
    node.get_by_label("資源池 ID").fill(project_id)
    node.get_by_label("席位總數").fill("2")
    node.get_by_label("授權 Project ID").fill(project_id)
    registered = issue_token(node.get_by_role("button", name="登錄並核發憑證"), "/admin/nodes")
    node_token = registered["token"]
    browser_task = call("POST", "/tasks", current["token"], {
        "workspace_id": "qa", "capability": "summarize", "input": {"text": "synthetic"},
        "idempotency_key": f"{project_id}-first",
    }, status=202).json()

    link("Agent 任務").click()
    page.get_by_label("篩選 Project").select_option(project_id)
    link("summarize").click()
    progress = page.get_by_role("region", name="任務進度")
    expect(progress).to_contain_text("排隊中")
    expect(progress).to_contain_text(browser_task["task_id"])
    call("POST", f"/nodes/{node_id}/register", node_token, {
        "capabilities": ["summarize"], "ready_model_ids": [],
    })

    link("執行節點").click()
    pool_path = f"/admin/resource-pools/{project_id}"
    pool_panel = page.get_by_role("region", name="實體資源池")
    node_row = page.get_by_role("row").filter(has_text=node_id)

    def lookup_pool():
        lookup = form("查詢資源池")
        lookup.get_by_label("資源池 ID").fill(project_id)
        with page.expect_response(lambda response: response.url.endswith(pool_path) and response.request.method == "GET") as result:
            lookup.get_by_role("button", name="查詢資源池").click()
        assert result.value.status == 200
        return result.value.json()

    def save_pool(capacity):
        editor = form("設定池總容量")
        editor.get_by_role("spinbutton", name="池總容量").fill("" if capacity is None else str(capacity))
        with page.expect_response(lambda response: response.url.endswith(pool_path) and response.request.method == "PUT") as result:
            editor.get_by_role("button", name="儲存容量").click()
        assert result.value.status == 200
        assert result.value.request.post_data_json == {"capacity": capacity}
        return result.value.json()

    def expect_pool_stats(capacity, occupied, available):
        for label, value in {"池總容量": capacity, "已用席位": occupied, "池內可用席位": available}.items():
            item = pool_panel.locator("dl > div").filter(has_text=label)
            expect(item.locator("dd")).to_have_text(value, timeout=8000)

    default_pool = {"pool_id": project_id, "capacity": None, "occupied_slots": 0, "available_slots": None}
    pool = lookup_pool()
    assert pool == default_pool
    expect_pool_stats("未設上限", "0", "依節點及 Project 限制")
    expect(node_row.get_by_role("cell", name="2／2")).to_be_visible()

    pool = save_pool(0)
    assert pool == {**default_pool, "capacity": 0, "available_slots": 0}
    expect_pool_stats("0", "0", "0")
    expect(pool_panel.get_by_text("暫停新派工", exact=True)).to_be_visible()
    expect(node_row.get_by_role("cell", name="0／2")).to_be_visible()
    call("POST", f"/nodes/{node_id}/claim", node_token, {"request_id": f"{project_id}-paused"}, status=204)
    waiting = call("GET", f"/tasks/{browser_task['task_id']}", current["token"]).json()
    assert (waiting["status"], waiting["reason_code"]) == ("queued", "capacity_exhausted")

    pool = save_pool(2)
    assert pool == {**default_pool, "capacity": 2, "available_slots": 2}
    expect_pool_stats("2", "0", "2")
    expect(pool_panel.get_by_text("暫停新派工", exact=True)).to_have_count(0)
    assignment = call("POST", f"/nodes/{node_id}/claim", node_token, {"request_id": f"{project_id}-claim"}).json()["assignment"]
    assert assignment["task_id"] == browser_task["task_id"]
    expect_pool_stats("2", "1", "1")
    expect(node_row.get_by_role("cell", name="1／2")).to_be_visible()
    if screenshots:
        pool_panel.screenshot(path=screenshots / "gateway-resource-pool.png")

    unlimited_with_lease = {**default_pool, "occupied_slots": 1}
    pool = save_pool(None)
    assert pool == unlimited_with_lease
    expect_pool_stats("未設上限", "1", "依節點及 Project 限制")
    pool = lookup_pool()
    assert pool == unlimited_with_lease

    link("Agent 任務").click()
    page.get_by_label("篩選 Project").select_option(project_id)
    link("summarize").click()
    expect(progress).to_contain_text("執行中")
    expect(progress).to_contain_text(assignment["attempt_id"])
    call("POST", f"/nodes/{node_id}/attempts/{assignment['attempt_id']}/finish", node_token, {
        "lease_version": assignment["lease_version"], "status": "failed", "reclaimed": True,
    })
    expect(progress.get_by_role("status")).to_contain_text("失敗")
    expect(progress).to_contain_text("節點回報執行失敗")

    page.set_viewport_size({"width": 390, "height": 844})
    assert page.evaluate("document.documentElement.scrollWidth === document.documentElement.clientWidth")
    if screenshots:
        page.screenshot(path=screenshots / "gateway-task-mobile.png", full_page=True)

    with page.expect_response(lambda response: "/v1/admin/audit?" in response.url) as audit:
        link("稽核紀錄").click()
    assert audit.value.status == 200
    if model_secret in audit.value.text() or old["token"] in audit.value.text() or current["token"] in audit.value.text():
        raise AssertionError("Credential appeared in audit response")
    page.get_by_label("篩選 Project").select_option(project_id)
    expect(page.get_by_role("table", name="Gateway 稽核事件")).to_contain_text("project.create")
    assert page.evaluate("localStorage.length === 0 && sessionStorage.length === 0")
    assert all("/v1/admin/" in request.url and not request.header_value("authorization")
               for request in browser_requests), "Browser used an unauthorized consumer transport"
    assert not errors, "Browser raised a JavaScript error"
    button("登出").click()
    expect(page.get_by_role("heading", name="登入 Agent Gateway")).to_be_visible()
    assert not any(item["name"] == "gateway_admin_session" for item in context.cookies())
    print(f"Gateway UI smoke passed for {project_id}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="http://127.0.0.1:4174", help="Admin frontend using a same-origin Gateway v1 proxy")
    parser.add_argument("--token-file", type=Path, help="Read the isolated Gateway admin token from a local file")
    parser.add_argument("--browser-channel", help="Use an installed browser channel such as chrome")
    parser.add_argument("--screenshots", type=Path)
    args = parser.parse_args()
    token = args.token_file.read_text().strip() if args.token_file else os.environ.get("GATEWAY_ADMIN_TOKEN")
    if not token:
        parser.error("Set GATEWAY_ADMIN_TOKEN or supply --token-file for the isolated service")
    if args.screenshots:
        args.screenshots.mkdir(parents=True, exist_ok=True)
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True, channel=args.browser_channel)
        try:
            run(browser, args.url.rstrip("/"), token, args.screenshots)
        finally:
            browser.close()


if __name__ == "__main__":
    main()
