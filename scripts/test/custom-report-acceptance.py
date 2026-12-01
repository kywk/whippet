#!/usr/bin/env python3
"""Black-box CR acceptance against a coordinator-provided synthetic fixture.

R5's scenario control accepts POST {mode}. The worker-facing target returns
the active mode in X-Whippet-QA-Scenario. The fault control accepts POST
{artifact: "custom-report.html"} and rejects that upload for the next Run.
The managed provider receipt is GET modelProbeUrl?marker=<id>, with the
observed marker, profileId, tool, outcome (allow/deny), and denial errorCode.
"""

import argparse
import base64
from contextlib import ExitStack, contextmanager
from dataclasses import dataclass, field
from html.parser import HTMLParser
import json
from pathlib import Path
import re
from select import select
from shutil import which
import ssl
import struct
import subprocess
from tempfile import TemporaryDirectory
import time
from urllib.error import HTTPError
from urllib.parse import urlencode, urljoin, urlsplit
from urllib.request import HTTPSHandler, HTTPRedirectHandler, ProxyHandler, Request, build_opener
from uuid import uuid4
import zlib


TERMINAL = {"succeeded", "failed", "cancelled", "timed_out", "interrupted"}
PNG_NAME = re.compile(r"data/[a-f0-9]{40}\.png\Z")
BEFORE = "送出訂單前"
AFTER = "送出訂單後的總額"
SYNTHETIC_PAGE = """<!doctype html><meta charset=utf-8><style>
body { margin: 0; font: 16px sans-serif; }
#summary { position: relative; width: 320px; height: 180px; background: white; }
#stage { position: absolute; left: 18px; top: 18px; width: 36px; height: 12px; background: #0c4a6e; }
#stage[data-submitted] { background: #166534; }
#total { position: absolute; left: 112px; top: 42px; width: 96px; height: 34px; }
button { position: absolute; left: 18px; top: 98px; }
</style>
<section id=summary data-testid=order-summary>
  <span id=stage></span><div id=total data-testid=order-total>42</div>
  <button type=button onclick="document.querySelector('#stage').setAttribute('data-submitted', '')">送出訂單</button>
</section>"""


def synthetic_script(target=None, invalid=False):
    mode = 'const mode = "normal"'
    if target:
        mode = (
            f"const response = await page.goto({json.dumps(target)})\n"
            '  const mode = await response?.headerValue("X-Whippet-QA-Scenario") ?? "normal"'
        )
    return f'''import {{ test, expect }} from "@playwright/test"
import {{ reportStep }} from "whippet/report"
test("CR synthetic order", async ({{ page }}) => {{
  test.setTimeout(60000)
  {mode}
  await page.setContent({json.dumps(SYNTHETIC_PAGE, ensure_ascii=False)})
  await reportStep(page, "submit-order", async () => {{
    await page.getByRole("button", {{ name: "送出訂單" }}).click()
    if (mode === "missing-target") {{
      await page.getByTestId("order-total").evaluate(element => element.remove())
    }} else {{
      const expected = {json.dumps('99') if invalid else 'mode === "assertion-fail" ? "99" : "42"'}
      expect(await page.getByTestId("order-total").textContent()).toBe(expected)
    }}
  }})
  await reportStep(page, "later-step", async () => {{
    if (mode === "hold") await page.waitForTimeout(25000)
    await expect(page.locator("#stage")).toHaveAttribute("data-submitted", "")
  }})
}})
'''


def capture_items(include_later=False):
    capture = {"capture": "element", "target": "[data-testid=order-summary]"}
    items = [
        {"id": "submit-before", "stepId": "submit-order", "timing": "before", "title": BEFORE, **capture},
        {"id": "submit-after", "stepId": "submit-order", "timing": "after", "title": AFTER, **capture,
         "highlight": "[data-testid=order-total]"},
    ]
    if include_later:
        items.append({"id": "later", "stepId": "later-step", "timing": "after", "title": "後續步驟", **capture})
    return items


class Blocked(Exception):
    """An acceptance prerequisite supplied by the coordinator is missing."""


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def emit(case, status, **detail):
    print(json.dumps({"case": case, "status": status, **detail}, ensure_ascii=False), flush=True)


def id_of(result, key="id"):
    value = result.get(key)
    require(isinstance(value, str) and value and re.fullmatch(r"[A-Za-z0-9_-]+", value), f"missing/invalid {key}")
    return value


def error_code(payload):
    error = payload.get("error") if isinstance(payload, dict) else None
    code = error.get("code") if isinstance(error, dict) else error
    return code if isinstance(code, str) and re.fullmatch(r"[a-z0-9_]+", code) else None


def origin_of(url):
    parsed = urlsplit(url)
    if parsed.scheme not in ("http", "https") or not parsed.hostname or parsed.username or parsed.password:
        raise ValueError("expected an HTTP(S) fixture URL without userinfo")
    return f"{parsed.scheme}://{parsed.netloc}"


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


@dataclass
class Response:
    status: int
    headers: object
    body: bytes

    def json(self):
        return json.loads(self.body) if self.body else None


class Http:
    def __init__(self, base, headers=None, ca_file=None):
        self.origin = origin_of(base)
        require(base.rstrip("/") == self.origin, "fixture origin must contain only a scheme and authority")
        self.headers = headers or {}
        tls = ssl.create_default_context(cafile=ca_file)
        self.opener = build_opener(NoRedirect(), ProxyHandler({}), HTTPSHandler(context=tls))

    def send(self, method, path, body=None, *, codes=(200,), headers=None):
        url = urljoin(self.origin + "/", path)
        require(origin_of(url) == self.origin and not urlsplit(url).fragment, "response URL left the supplied fixture origin")
        request_headers = {"Accept": "application/json", **self.headers, **(headers or {})}
        data = None
        if body is not None:
            data = json.dumps(body).encode()
            request_headers["Content-Type"] = "application/json"
        request = Request(url, data=data, headers=request_headers, method=method)
        try:
            response = self.opener.open(request, timeout=20)
        except HTTPError as error:
            response = error
        label = f"{method} {urlsplit(url).path}"
        with response:
            result = Response(response.status, response.headers, response.read(65 * 1024 * 1024 + 1))
        require(len(result.body) <= 65 * 1024 * 1024, f"{label}: fixture response exceeds 65 MiB")
        if result.status not in codes:
            try:
                code = error_code(result.json())
            except (UnicodeError, ValueError):
                code = None
            raise AssertionError(f"{label}: HTTP {result.status} {code or ''}, expected {codes}")
        return result

    def api(self, method, path, body=None, *, codes=(200,)):
        return self.send(method, "/api" + path, body, codes=codes).json()

    def html(self, path):
        url = urljoin(self.origin, path)
        for _ in range(4):
            response = self.send("GET", url, codes=(200, 301, 302, 303, 307, 308))
            if response.status == 200:
                require(response.headers.get_content_type() == "text/html", "report link did not return HTML")
                return response
            location = response.headers.get("Location")
            require(location, "report redirect did not provide a location")
            url = urljoin(url, location)
        raise AssertionError("report link exceeded four responses")


def png_rows(payload):
    """Read the RGB channels from a non-interlaced 8-bit browser screenshot."""
    require(payload.startswith(b"\x89PNG\r\n\x1a\n"), "evidence is not PNG")
    offset = 8
    dimensions = None
    compressed = bytearray()
    while offset + 12 <= len(payload):
        length, kind = struct.unpack_from(">I4s", payload, offset)
        require(offset + length + 12 <= len(payload), "truncated PNG chunk")
        data = payload[offset + 8:offset + 8 + length]
        offset += length + 12
        if kind == b"IHDR":
            dimensions = struct.unpack(">IIBBBBB", data)
        elif kind == b"IDAT":
            compressed.extend(data)
        elif kind == b"IEND":
            break
    require(dimensions is not None, "PNG has no dimensions")
    width, height, depth, color, compression, filtering, interlace = dimensions
    require(0 < width <= 1280 and 0 < height <= 720, f"unexpected element capture size {width}×{height}")
    require(depth == 8 and color in (2, 6) and not (compression or filtering or interlace), "unsupported screenshot PNG format")
    channels = 3 if color == 2 else 4
    stride = width * channels
    size = (stride + 1) * height
    raw = zlib.decompressobj().decompress(compressed, size + 1)
    require(len(raw) == size, "PNG scanline length mismatch")
    previous = bytearray(stride)
    rows = []
    for offset in range(0, len(raw), stride + 1):
        method = raw[offset]
        require(method in range(5), "unsupported PNG row filter")
        row = bytearray(raw[offset + 1:offset + 1 + stride])
        for column, value in enumerate(row):
            left = row[column - channels] if column >= channels else 0
            above = previous[column]
            if method == 1:
                value += left
            elif method == 2:
                value += above
            elif method == 3:
                value += (left + above) // 2
            elif method == 4:
                upper_left = previous[column - channels] if column >= channels else 0
                estimate = left + above - upper_left
                value += min((left, above, upper_left), key=lambda neighbor: abs(estimate - neighbor))
            row[column] = value & 255
        rows.append(row)
        previous = row
    return width, height, channels, rows


def screenshot_checks(before, after):
    def inspect(payload, submitted):
        width, height, channels, rows = png_rows(payload)
        require(abs(width / height - 320 / 180) < 0.02, "PNG does not match the selected order summary")

        def pixel(x, y):
            position = round(x * width / 320) * channels
            return tuple(rows[round(y * height / 180)][position:position + 3])

        marker = (22, 101, 52) if submitted else (12, 74, 110)
        require(pixel(28, 23) == marker, "PNG was captured on the wrong side of the submit action")
        red = (220, 38, 38)
        for edge, lanes in (
            ("top", [[(x, y) for y in range(35, 49)] for x in range(120, 200, 4)]),
            ("bottom", [[(x, y) for y in range(69, 83)] for x in range(120, 200, 4)]),
            ("left", [[(x, y) for x in range(105, 119)] for y in range(48, 71, 3)]),
            ("right", [[(x, y) for x in range(201, 215)] for y in range(48, 71, 3)]),
        ):
            covered = sum(any(pixel(x, y) == red for x, y in lane) for lane in lanes)
            require(covered >= len(lanes) * 0.75 if submitted else covered == 0,
                    f"unexpected highlight coverage along the total's {edge} edge")

    inspect(before, False)
    inspect(after, True)


@dataclass
class Draft:
    test_id: str
    session_id: str
    revision: int
    validation_id: str | None = None
    context_revision: int | None = None

    @property
    def path(self):
        return f"/tests/{self.test_id}"

    @property
    def report(self):
        return f"{self.path}/editing-sessions/{self.session_id}/custom-report"

    def edit_body(self):
        return {"editingSessionId": self.session_id, "revision": self.revision}


@dataclass
class Evidence:
    index: dict
    html: str
    images: dict = field(default_factory=dict)


class ImageSources(HTMLParser):
    def __init__(self):
        super().__init__()
        self.sources = []

    def handle_starttag(self, tag, attrs):
        if tag == "img":
            source = dict(attrs).get("src")
            if source:
                self.sources.append(source)


# Use Chrome's DevTools connection when this host has Chrome and Node but no
# Python Playwright installation. Browser state lives in a disposable profile.
CDP_BRIDGE = r"""
const readline = require('node:readline');
const write = value => process.stdout.write(JSON.stringify(value) + '\n');
(async () => {
  const endpoint = new URL('/json/new?about:blank', process.argv[1]);
  const created = await fetch(endpoint, {method:'PUT', signal:AbortSignal.timeout(8000)});
  if (!created.ok) throw Error('Could not open the isolated Chrome tab');
  const target = await created.json();
  const ws = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(Error('DevTools connection timed out')), 8000);
    ws.onopen = () => { clearTimeout(timer); resolve(); };
    ws.onerror = () => { clearTimeout(timer); reject(Error('DevTools connection failed')); };
  });
  const input = readline.createInterface({input: process.stdin});
  let id = 0;
  for await (const line of input) {
    const {method, params} = JSON.parse(line);
    id += 1;
    const reply = await new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(Error(method + ' timed out')), 20000);
      ws.onmessage = event => {
        const value = JSON.parse(event.data);
        if (value.id === id) { clearTimeout(timer); resolve(value); }
      };
      ws.send(JSON.stringify({id, method, params}));
    });
    write(reply);
  }
  ws.close();
  await fetch(new URL('/json/close/' + target.id, endpoint), {signal:AbortSignal.timeout(2000)});
})().catch(error => { write({error:{message:error.message}}); process.exitCode = 1; });
"""


class DevToolsPage:
    def __init__(self, process):
        self.process = process

    def call(self, method, **params):
        self.process.stdin.write(json.dumps({"method": method, "params": params}) + "\n")
        self.process.stdin.flush()
        require(select([self.process.stdout], [], [], 30)[0], f"Chrome DevTools {method} response timed out")
        line = self.process.stdout.readline()
        require(line, "Chrome did not return a DevTools response")
        reply = json.loads(line)
        require("error" not in reply, f"Chrome DevTools {method}: {reply.get('error', {}).get('message', '')}")
        return reply["result"]

    def goto(self, url):
        result = self.call("Page.navigate", url=url)
        require(not result.get("errorText"), f"Chrome could not open fixture UI: {result.get('errorText')}")

    def evaluate(self, js):
        result = self.call("Runtime.evaluate", expression=js, returnByValue=True, awaitPromise=True)
        require("exceptionDetails" not in result, "UI probe failed while reading the rendered page")
        return result["result"].get("value")

    def screenshot(self):
        return base64.b64decode(self.call("Page.captureScreenshot", format="png")["data"])

    def accessible(self, name, roles=(), *, within=None, prefix=False):
        name = " ".join(name.split())
        nodes = self.call("Accessibility.getFullAXTree")["nodes"]
        if within is not None:
            scope_role, scope_name = within
            scope = next((node for node in nodes if not node.get("ignored")
                          and node.get("role", {}).get("value") == scope_role
                          and node.get("name", {}).get("value") == scope_name), None)
            if not scope:
                return None
            by_id = {node["nodeId"]: node for node in nodes}
            pending = list(scope.get("childIds", []))
            nodes = []
            while pending:
                child = by_id.get(pending.pop())
                if child:
                    nodes.append(child)
                    pending.extend(child.get("childIds", []))
        for node in nodes:
            if node.get("ignored") or (roles and node.get("role", {}).get("value") not in roles):
                continue
            label = " ".join(node.get("name", {}).get("value", "").split())
            if label == name or (prefix and label.startswith(name)):
                return node
        return None

    def activate(self, node):
        object_id = self.call("DOM.resolveNode", backendNodeId=node["backendDOMNodeId"])["object"]["objectId"]
        output = self.call("Runtime.callFunctionOn", objectId=object_id, returnByValue=True, functionDeclaration="""function () {
            if (this.tagName === 'OPTION') {
                const select = this.closest('select');
                select.value = this.value;
                select.dispatchEvent(new Event('input', {bubbles: true}));
                select.dispatchEvent(new Event('change', {bubbles: true}));
            } else {
                this.click();
            }
        }""")
        require("exceptionDetails" not in output, "QA UI could not activate the visible control")


def stop_process(process):
    if process.poll() is None:
        process.terminate()
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait(timeout=5)


@contextmanager
def chromium_page(config, headers):
    node = which("node")
    fallback = Path("/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")
    chrome = config.get("browserExecutable") or which("google-chrome") or which("chromium")
    if not chrome and fallback.is_file():
        chrome = str(fallback)
    endpoint = config.get("browserCdpUrl")
    if not node or not (endpoint or chrome):
        raise Blocked("UI requires existing Chrome plus Node with WebSocket support")
    with ExitStack() as stack:
        if not endpoint:
            folder = Path(stack.enter_context(TemporaryDirectory(prefix="whippet-cr-ui-")))
            process = subprocess.Popen([chrome, "--headless", "--no-first-run", "--disable-background-networking",
                                        "--remote-debugging-port=0", "--window-size=1280,900",
                                        f"--user-data-dir={folder}", "about:blank"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            stack.callback(stop_process, process)
            port_file = folder / "DevToolsActivePort"
            deadline = time.monotonic() + 8
            while not port_file.is_file() and process.poll() is None and time.monotonic() < deadline:
                time.sleep(0.1)
            if not port_file.is_file():
                raise Blocked("existing Chrome did not expose its temporary DevTools port")
            endpoint = f"http://127.0.0.1:{int(port_file.read_text().splitlines()[0])}"
        origin_of(endpoint)
        with subprocess.Popen([node, "-e", CDP_BRIDGE, endpoint], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                              stderr=subprocess.DEVNULL, text=True) as bridge:
            page = DevToolsPage(bridge)
            try:
                page.call("Page.enable")
                page.call("Network.enable")
                page.call("Accessibility.enable")
                if headers:
                    page.call("Network.setExtraHTTPHeaders", headers=headers)
                yield page
            finally:
                bridge.stdin.close()
                try:
                    bridge.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    stop_process(bridge)


class Acceptance:
    def __init__(self, config, timeout, evidence_dir):
        require(config.get("synthetic") is True, "config must explicitly identify the coordinator's synthetic fixture")
        self.config = config
        self.workspace = id_of(config, "workspaceId")
        self.other_workspace = id_of(config, "otherWorkspaceId")
        require(self.workspace != self.other_workspace, "the synthetic workspaces must be distinct")
        self.ca_file = config.get("caFile")
        self.api = Http(config["apiOrigin"], config.get("qaHeaders"), self.ca_file)
        self.unauthenticated = Http(config["apiOrigin"], ca_file=self.ca_file)
        self.other = Http(config["apiOrigin"], config.get("otherHeaders"), self.ca_file)
        self.admin = Http(config["apiOrigin"], config.get("adminHeaders", config.get("qaHeaders")), self.ca_file)
        self.timeout = timeout
        self.evidence_dir = evidence_dir
        self.tag = "CR-QA-" + uuid4().hex[:10]
        self.case = "setup"
        self.ui_blocks = set()
        self.test_names = {}
        self.agent_bearer = config.get("agentToken")

    def record(self, check, **detail):
        emit(self.case, "pass", check=check, **detail)

    def poll(self, label, fetch, predicate, seconds=None):
        deadline = time.monotonic() + (self.timeout if seconds is None else seconds)
        while True:
            result = fetch()
            if predicate(result):
                return result
            if time.monotonic() >= deadline:
                raise AssertionError(f"timed out waiting for {label}")
            time.sleep(0.35)

    def save(self, name, payload):
        if self.evidence_dir is not None:
            folder = self.evidence_dir / self.tag / self.case
            folder.mkdir(parents=True, exist_ok=True)
            (folder / name).write_bytes(payload)

    def open_draft(self, test_id):
        reply = self.api.api("POST", f"/tests/{test_id}/editing-session", {}, codes=(200, 201))["session"]
        return Draft(test_id, id_of(reply), reply["draft"]["revision"], context_revision=reply.get("contextRevision"))

    def new_draft(self, name, *, target=None, invalid=False, seed_script=True):
        full_name = f"{self.tag} {name}"
        test = self.api.api("POST", f"/workspaces/{self.workspace}/tests", {
            "name": full_name, "description": "Synthetic custom-report acceptance",
        }, codes=(201,))
        draft = self.open_draft(id_of(test))
        self.test_names[draft.test_id] = full_name
        if seed_script:
            self.update_script(draft, synthetic_script(target, invalid))
        return draft

    def update_script(self, draft, script):
        state = self.api.api("PUT", draft.path + "/draft", {**draft.edit_body(), "script": script})
        draft.revision = state["revision"]
        draft.validation_id = None

    def run(self, run_id, actor=None):
        return (actor or self.api).api("GET", f"/runs/{run_id}")

    def done(self, run_id, status="succeeded"):
        run = self.poll(run_id, lambda: self.run(run_id), lambda read: read["status"] in TERMINAL)
        allowed = (status,) if isinstance(status, str) else status
        require(run["status"] in allowed, f"Run {run_id}: expected {' or '.join(allowed)}, got {run['status']}")
        return run

    def validate(self, draft, status="succeeded"):
        result = self.api.api("POST", draft.path + "/draft/validate", draft.edit_body(), codes=(202,))
        draft.validation_id = id_of(result)
        return self.done(draft.validation_id, status)

    def state(self, draft):
        return self.api.api("GET", draft.report)

    def change(self, draft, method, suffix, body, *, state=None, actor=None, codes=(200,)):
        state = self.state(draft) if state is None else state
        return (actor or self.api).api(method, draft.report + suffix, {
            "revision": draft.revision, "stateRevision": state["stateRevision"], **body,
        }, codes=codes)

    def decide(self, draft, action, **fields):
        return self.change(draft, "POST", "/decision", {"action": action, **fields})

    def settings(self, draft, items):
        return self.change(draft, "PUT", "", {"settings": {"schemaVersion": 1, "items": items}})

    def prepare(self, draft, items):
        self.validate(draft)
        self.decide(draft, "confirm_behavior")
        self.decide(draft, "configure")
        self.settings(draft, items)

    def preview(self, draft, *, request_id=None, source=None, replay=False):
        request_id = request_id or str(uuid4())
        state = self.state(draft)
        body = {"requestId": request_id}
        if source is not None:
            body["sourcePreviewId"] = id_of(source)
        result = self.change(draft, "POST", "/previews", body, state=state, codes=(202,))
        if replay:
            duplicate = self.change(draft, "POST", "/previews", body, state=state, codes=(200, 202))
            for key in ("id", "evidenceRunId"):
                require(id_of(result, key) == id_of(duplicate, key), f"duplicate preview changed {key}")
        preview_id = id_of(result)
        self.record("preview-created", testId=draft.test_id, previewId=preview_id, runId=id_of(result, "evidenceRunId"))
        return self.poll(preview_id, lambda: self.api.api("GET", f"{draft.report}/previews/{preview_id}"),
                         lambda read: read["status"] != "pending" and read["runStatus"] in TERMINAL)

    def adopt(self, draft, preview, *, state=None, actor=None, denied=(), replay=False):
        state = self.state(draft) if state is None else state
        preview_id = id_of(preview)
        body = {"previewId": preview_id, "requestId": str(uuid4())}
        statuses = (403,) if denied == ("forbidden",) else (409,) if denied else (200,)
        result = self.change(draft, "POST", "/adopt", body, state=state, actor=actor, codes=statuses)
        if denied:
            require(error_code(result) in denied, f"adoption was rejected with {error_code(result)}, expected {denied}")
            return
        require(id_of(result, "adoptedPreviewId") == preview_id, "adoption did not identify the chosen preview")
        if replay:
            duplicate = self.change(draft, "POST", "/adopt", body, state=state)
            require(result == duplicate, "adoption replay did not return the original receipt")
            changed = self.change(draft, "POST", "/adopt", {**body, "previewId": str(uuid4())}, state=state, codes=(409,))
            require(error_code(changed) == "conflict", "changed payload could reuse an adoption idempotency key")
        return body, state, result

    def manual_run(self, draft, body=None):
        return id_of(self.api.api("POST", draft.path + "/runs", body, codes=(201, 202)))

    def version(self, draft, version_id):
        return self.api.api("GET", draft.path + "/versions/" + version_id)

    def history(self, draft, scope="formal"):
        query = f"view=summary&scope={scope}"
        if scope == "editing":
            query += "&editingSessionId=" + draft.session_id
        return self.api.api("GET", f"{draft.path}/runs?{query}")["items"]

    def publish(self, draft, adopted_preview=None):
        summary = self.api.api("POST", draft.path + "/draft/summary", {
            **draft.edit_body(), "validationRunId": draft.validation_id,
        }, codes=(200, 202))
        summary_id = id_of(summary["run"])
        self.done(summary_id)
        body = {**draft.edit_body(), "summaryRunId": summary_id, "confirmed": True}
        version_id = id_of(self.api.api("POST", draft.path + "/publish", body, codes=(201,)))
        if adopted_preview is not None:
            version = self.version(draft, version_id)
            require(version["hasCustomReport"] is True, "publication did not freeze the adopted report settings")
            if source := version.get("customReportPreviewId"):
                require(source == id_of(adopted_preview), "published version refers to a different report preview")
        self.record("published", testId=draft.test_id, versionId=version_id, validationRunId=draft.validation_id)
        return version_id

    def artifact_names(self, run_id):
        result = self.api.api("GET", f"/runs/{run_id}/artifacts")
        return {entry["name"] for entry in result["items"]}

    def ready_preview(self, draft, preview, names):
        run_id = id_of(preview, "evidenceRunId")
        require(preview["draftRevision"] == draft.revision, "preview does not identify the current draft revision")
        require(preview["status"] == "ready" and preview["runStatus"] == "succeeded", f"preview {id_of(preview)} is not ready")
        require(preview.get("reportUrl") and preview.get("indexUrl"), "ready preview has no public report/index URL")
        report = self.evidence(run_id, report_url=preview["reportUrl"], index_url=preview["indexUrl"])
        self.verify_index(report.index, run_id, draft.test_id, names=names)
        require(report.index["testStatus"] == "succeeded", "preview index disagrees with the Run outcome")
        require(report.index.get("revision") == draft.revision, "preview index has the wrong draft revision")
        require(id_of(report.index, "runId") in report.html and report.index["startedAt"], "preview omits Run or execution time")
        return report

    def formal_report(self, draft, run, version_id, names):
        run_id = id_of(run)
        require(run.get("customReportEnabled") is True and run.get("customReportStatus") == "ready",
                f"Run {run_id}: custom report is not ready")
        require(run.get("customReportUrl"), f"Run {run_id}: report URL is absent")
        report = self.evidence(run_id, report_url=run["customReportUrl"])
        self.verify_index(report.index, run_id, draft.test_id, names=names)
        require(report.index["versionId"] == version_id and report.index["testStatus"] == run["status"],
                f"Run {run_id}: report version/outcome does not match the formal Run")
        return report

    @contextmanager
    def ui_page(self, draft, *, editing=False):
        origin = self.kit_url("uiOrigin")
        ui = self.config.get("ui", {})
        workspace = ui.get("workspaceName") or self.api.api("GET", f"/workspaces/{self.workspace}")["name"]
        test = self.test_names[draft.test_id]
        with chromium_page(self.config, self.config.get("uiHeaders", self.config.get("qaHeaders", {}))) as page:
            if self.config.get("uiIgnoreHttpsErrors") is True:
                page.call("Security.setIgnoreCertificateErrors", ignore=True)
            page.goto(urljoin(origin, "/"))
            sidebar = self.poll("Workspace sidebar", lambda: (
                page.accessible("Workspace 與測試", ("navigation",))
                or page.accessible("測試列表", ("button",))
            ), bool, seconds=min(self.timeout, 20))
            if sidebar["role"]["value"] == "button":
                page.activate(sidebar)
            test_list = ("list", "測試案例")
            if not page.accessible(test, ("button",), within=test_list, prefix=True):
                more = self.wait_accessible(page, "更多功能", ("button",), within=("navigation", "Workspace 與測試"))
                page.activate(more)
                page.activate(self.wait_accessible(page, workspace, ("button",), within=("group", "切換 Workspace")))
            page.activate(self.wait_accessible(page, test, ("button",), within=test_list, prefix=True))
            heading = self.wait_accessible(page, test, ("heading",))
            require(any(entry["name"] == "level" and entry["value"].get("value") == 1 for entry in heading.get("properties", [])),
                    "synthetic Test did not open at the primary heading")
            if editing:
                tab = self.poll("Test editing tab", lambda: (page.accessible("對話編輯", ("tab", "button"), prefix=True)
                                                            or page.accessible("調整測試腳本", ("tab", "button"), prefix=True)),
                                bool, seconds=min(self.timeout, 15))
                page.activate(tab)
                editor = self.poll("editing session controls", lambda: (page.accessible("測試需求或修改訊息", ("textbox",))
                                                                         or page.accessible("繼續調整", ("button",))),
                                   bool, seconds=min(self.timeout, 15))
                if editor["role"]["value"] == "button":
                    page.activate(editor)
                self.wait_accessible(page, "測試需求或修改訊息", ("textbox",))
            yield page

    def wait_accessible(self, page, name, roles=(), *, within=None, prefix=False, enabled=False):
        def usable(node):
            return node and (not enabled or not any(
                item["name"] == "disabled" and item["value"].get("value") for item in node.get("properties", [])
            ))

        return self.poll(f"UI {name}", lambda: page.accessible(name, roles, within=within, prefix=prefix), usable,
                         seconds=min(self.timeout, 30 if enabled else 15))

    def validation_tab(self, page):
        control = self.poll("validation panel or tab", lambda: (page.accessible("驗證", ("region",))
                            or page.accessible("驗證與發佈", ("tab", "button"), prefix=True)), bool,
                            seconds=min(self.timeout, 15))
        if control["role"]["value"] != "region":
            page.activate(control)
        self.wait_accessible(page, "驗證", ("region",))

    def observe_unoffered(self, draft, validation):
        try:
            with self.ui_page(draft, editing=True) as page:
                self.validation_tab(page)
                self.wait_accessible(page, validation, ("StaticText",), within=("region", "驗證"))
                if validation == "通過":
                    self.wait_accessible(page, "確認腳本行為正確", ("button",))
                require(not page.accessible("要為這份測試設定客製報告嗎？") and not page.accessible("設定報告", ("button",)),
                        f"QA UI proactively offered report setup at validation {validation}")
                if self.evidence_dir is not None:
                    self.save(f"validation-{validation}.png", page.screenshot())
            self.record("ui-offer-gated", validation=validation, testId=draft.test_id)
        except Blocked as error:
            self.ui_blocks.add(str(error))

    def confirm_and_skip(self, draft):
        skipped = "已略過客製報告。可照常檢視發佈資格。"
        invitation = "要為這份測試設定客製報告嗎？"
        try:
            with self.ui_page(draft, editing=True) as page:
                self.validation_tab(page)
                page.activate(self.wait_accessible(page, "確認腳本行為正確", ("button",)))
                self.wait_accessible(page, "客製報告", ("region",))
                self.wait_accessible(page, invitation)
                self.wait_accessible(page, "設定報告", ("button",))
                if self.evidence_dir is not None:
                    self.save("report-offer.png", page.screenshot())
                page.activate(self.wait_accessible(page, "略過", ("button",)))
                self.wait_accessible(page, skipped, ("StaticText",))
            with self.ui_page(draft, editing=True) as reopened:
                self.validation_tab(reopened)
                self.wait_accessible(reopened, skipped, ("StaticText",))
                require(not reopened.accessible(invitation), "QA UI re-offered setup after skip")
                if self.evidence_dir is not None:
                    self.save("reopened-skipped.png", reopened.screenshot())
            self.record("ui-confirm-skip-and-reopen", testId=draft.test_id)
        except Blocked as error:
            self.ui_blocks.add(str(error))
            self.decide(draft, "confirm_behavior")
            self.decide(draft, "skip")

    def history_control(self, page, run_id, name, tag, *, activate=False):
        selector = f'[data-run-id="{run_id}"]'
        return page.evaluate(f"""(() => {{
            const row = document.querySelector({json.dumps(selector)});
            const match = [...(row?.querySelectorAll({json.dumps(tag)}) ?? [])].find(node =>
                node.getClientRects().length && (node.getAttribute('aria-label') || node.innerText).trim() === {json.dumps(name)});
            if (!match) return false;
            if ({json.dumps(activate)}) match.click();
            return true;
        }})()""")

    def observe_run_controls(self, draft, version_id, old_version, selections):
        try:
            with self.ui_page(draft) as page:
                self.wait_accessible(page, "執行正式版本", ("button",))
                self.wait_accessible(page, "正式執行歷史")
                for run_id, enabled in selections.items():
                    self.poll("standard report link in Run history", lambda: self.history_control(page, run_id, "開啟報告（新分頁）", "a"),
                              bool, seconds=min(self.timeout, 10))
                    row = f'[data-run-id="{run_id}"]'
                    label = "已啟用客製報告" if enabled else "未啟用客製報告"
                    require(page.evaluate(f"document.querySelector({json.dumps(row)})?.innerText.includes({json.dumps(label)})"),
                            "Run history omitted the recorded report selection")
                    action = self.history_control(page, run_id, "查看客製報告", "button", activate=enabled)
                    require(action is enabled, "Run history does not show its recorded custom report selection")
                    if enabled:
                        self.poll("custom report link for the selected Run", lambda: page.evaluate(f"""
                            [...document.querySelectorAll('a')].some(a => a.getClientRects().length &&
                                (a.getAttribute('aria-label') || a.innerText).trim() === '開啟客製報告（新分頁）' &&
                                a.href.includes({json.dumps('/runs/' + run_id + '/')}))
                        """), bool, seconds=min(self.timeout, 10))
                if opener := self.config.get("ui", {}).get("runOptionsButton"):
                    page.activate(self.wait_accessible(page, opener, ("button",)))
                name = "產出客製報告"
                checkbox = self.wait_accessible(page, name, ("checkbox",), prefix=True)
                properties = {entry["name"]: entry["value"].get("value") for entry in checkbox.get("properties", [])}
                require(properties.get("checked") == "true" and not properties.get("disabled"), "configured version did not default to a checked report option")
                page.activate(checkbox)
                updated = self.wait_accessible(page, name, ("checkbox",), prefix=True)
                require(any(entry["name"] == "checked" and entry["value"].get("value") == "false" for entry in updated.get("properties", [])),
                        "QA cannot uncheck the manual Run report option")
                if self.evidence_dir is not None:
                    self.save("manual-run-unchecked.png", page.screenshot())
                before = {id_of(run) for run in self.history(draft)}
                page.activate(self.wait_accessible(page, "執行正式版本", ("button",)))
                created = self.poll("formal Run requested by QA UI", lambda: [
                    row for row in self.history(draft) if id_of(row) not in before
                ], bool)
                require(len(created) == 1, "one UI action did not create exactly one formal Run")
                run_id = id_of(created[0])
                run = self.done(run_id)
                require(run["versionId"] == version_id and run["customReportEnabled"] is False,
                        "UI ignored the unchecked report option")
                self.api.html(run["reportUrl"])
                self.poll("report option reset after submission", lambda: page.accessible(name, ("checkbox",), prefix=True),
                          lambda node: node and any(entry["name"] == "checked" and entry["value"].get("value") == "true"
                                                    for entry in node.get("properties", [])),
                          seconds=min(self.timeout, 10))
            self.record("ui-run-toggle-and-history", testId=draft.test_id, versionId=version_id,
                        oldVersionId=old_version, runId=run_id)
        except Blocked as error:
            self.ui_blocks.add(str(error))

    def verify_index(self, result, run_id, test_id, *, status="complete", names=None):
        require(result["schemaVersion"] == 1 and result["status"] == status, f"Run {run_id}: bad report index state")
        require(result["runId"] == run_id and result["testId"] == test_id, f"Run {run_id}: index belongs to another Run or Test")
        id_of(result, "attemptId")
        items = result["items"]
        if names is not None:
            require([item["id"] for item in items] == names, f"Run {run_id}: report item order does not match the QA plan")
        for item in items:
            if "artifact" in item:
                require(PNG_NAME.fullmatch(item["artifact"]), f"Run {run_id}: invalid report screenshot link")
            if item["status"] in {"missing", "not_run", "partial"}:
                require(item.get("reason"), f"Run {run_id}: missing reason for incomplete evidence")

    def evidence(self, run_id, *, report_url=None, index_url=None):
        base = f"/api/runs/{run_id}/artifacts/"
        html = self.api.html(report_url or base + "custom-report.html")
        index = self.api.send("GET", index_url or base + "custom-report.json")
        require(index.headers.get_content_type() == "application/json", f"Run {run_id}: wrong index media type")
        report = Evidence(index.json(), html.body.decode("utf-8"))
        markup = ImageSources()
        markup.feed(report.html)
        self.save(run_id + "-custom-report.json", index.body)
        for item in report.index["items"]:
            name = item.get("artifact")
            if name:
                require(PNG_NAME.fullmatch(name), f"Run {run_id}: screenshot link is outside the artifact contract")
                for source in markup.sources:
                    parsed = urlsplit(source)
                    if parsed.path == name and not (parsed.netloc or parsed.scheme):
                        break
                    if (parsed.path.startswith(f"/api/runs/{run_id}/") and parsed.path.endswith("/" + name)
                            and origin_of(urljoin(self.api.origin, source)) == self.api.origin):
                        break
                else:
                    raise AssertionError(f"Run {run_id}: report HTML does not display its indexed image {id_of(item)}")
                image = self.api.send("GET", base + name)
                require(image.headers.get_content_type() == "image/png" and image.body.startswith(b"\x89PNG\r\n\x1a\n"),
                        f"Run {run_id}: screenshot is unreadable")
                report.images[item["id"]] = image.body
                self.save(run_id + "-" + id_of(item) + ".png", image.body)
        return report

    def kit_url(self, name):
        url = self.config.get(name)
        if not url:
            raise Blocked(f"fixture requires {name}")
        origin_of(url)
        return url

    def control(self, name, body):
        url = self.kit_url(name)
        fixture = Http(origin_of(url), self.config.get("fixtureHeaders"), self.ca_file)
        return fixture.send("POST", url, body, codes=(200, 202, 204)).json()

    @contextmanager
    def scenario(self, mode):
        self.control("scenarioUrl", {"mode": mode})
        try:
            yield
        finally:
            self.control("scenarioUrl", {"mode": "normal"})

    def r1(self):
        draft = self.new_draft("R1 skip", invalid=True)
        self.validate(draft, "failed")
        state = self.state(draft)
        require(state["validationReady"] is False and state["behaviorConfirmed"] is False, "failed validation unlocked report setup")
        self.observe_unoffered(draft, "失敗")
        denial = self.change(draft, "POST", "/decision", {"action": "confirm_behavior"}, state=state, codes=(409,))
        require(error_code(denial) == "conflict", "failed validation did not produce a confirmation conflict")
        self.record("failed-validation-gate", testId=draft.test_id, runId=draft.validation_id)

        self.update_script(draft, synthetic_script())
        self.validate(draft)
        state = self.state(draft)
        require(state["validationReady"] is True and state["behaviorConfirmed"] is False and state["decision"] == "undecided",
                "validation automatically confirmed QA behavior")
        self.observe_unoffered(draft, "通過")
        denial = self.change(draft, "POST", "/decision", {"action": "configure"}, state=state, codes=(409,))
        require(error_code(denial) == "conflict", "setup was not gated on human behavior confirmation")
        self.confirm_and_skip(draft)
        reopened = self.open_draft(draft.test_id)
        require(reopened.revision == draft.revision and self.state(reopened)["decision"] == "skip",
                "reopening the draft lost the QA skip decision")
        version_id = self.publish(draft)
        require(self.version(draft, version_id)["hasCustomReport"] is False, "skip did not publish a plain version")
        self.record("skip-persisted-and-published", testId=draft.test_id, versionId=version_id)

    def r2(self):
        draft = self.new_draft("R2 reorder and retake")
        items = capture_items()
        self.prepare(draft, items)
        first = self.preview(draft)
        report = self.ready_preview(draft, first, ["submit-before", "submit-after"])
        require([item["timing"] for item in report.index["items"]] == ["before", "after"], "index omits the requested timing distinction")
        require(BEFORE in report.html and AFTER in report.html and report.html.index(BEFORE) < report.html.index(AFTER),
                "initial HTML does not show evidence in plan order")
        require(set(report.images) == {"submit-before", "submit-after"}, "preview should produce two distinct evidence items")
        screenshot_checks(report.images["submit-before"], report.images["submit-after"])
        self.record("before-after-and-highlight", previewId=id_of(first), runId=id_of(first, "evidenceRunId"))

        reordered_after = {**items[1], "title": AFTER + "（重排）"}
        self.settings(draft, [reordered_after, items[0]])
        reordered = self.preview(draft, source=first)
        same = self.ready_preview(draft, reordered, ["submit-before", "submit-after"])
        require(id_of(reordered) != id_of(first) and reordered.get("sourcePreviewId") == id_of(first), "reorder did not create a derived preview")
        require(reordered["settings"]["items"] == [reordered_after, items[0]], "derived preview did not retain the edited plan")
        require(reordered["evidenceRunId"] == first["evidenceRunId"] and same.index["attemptId"] == report.index["attemptId"],
                "copy/order-only edit reran the test")
        require(same.index == report.index and same.images == report.images, "reorder changed the original evidence index or screenshots")
        require(same.html.index(reordered_after["title"]) < same.html.index(BEFORE), "reordered HTML still shows the original order")
        self.record("reorder-reused-run", previewId=id_of(reordered), runId=id_of(reordered, "evidenceRunId"))

        self.settings(draft, [{**reordered_after, "timing": "before"}, items[0]])
        denied = self.change(draft, "POST", "/previews", {"requestId": str(uuid4()), "sourcePreviewId": id_of(reordered)}, codes=(409,))
        require(error_code(denied) == "conflict", "changed capture timing was eligible for evidence reuse")
        retake = self.preview(draft)
        fresh = self.ready_preview(draft, retake, ["submit-after", "submit-before"])
        require(retake["evidenceRunId"] != first["evidenceRunId"] and fresh.index["attemptId"] != report.index["attemptId"],
                "changed timing did not produce a fresh Run and attempt")
        require(all(item["timing"] == "before" for item in fresh.index["items"]), "new Run still used the previous timing")
        self.record("timing-change-required-new-run", previewId=id_of(retake), runId=id_of(retake, "evidenceRunId"))

    def r3(self):
        prior = self.new_draft("R3 stale preview")
        original = [{**capture_items()[0], "title": "舊正式版本的取證設定"}]
        old_version = self.publish_configured(prior, original)
        draft = self.open_draft(prior.test_id)
        self.update_script(draft, synthetic_script() + "\n// stale-preview fixture draft\n")
        self.prepare(draft, capture_items())
        stale = self.preview(draft)
        self.ready_preview(draft, stale, ["submit-before", "submit-after"])
        old_state = self.state(draft)
        other_tab = Draft(draft.test_id, draft.session_id, draft.revision)
        edited_script = synthetic_script() + "\n// saved in another QA tab\n"
        try:
            with self.ui_page(draft, editing=True) as page:
                self.validation_tab(page)
                adopt_button = self.wait_accessible(page, "採用此預覽", ("button",),
                                                    within=("region", "客製報告"), enabled=True)
                self.update_script(other_tab, edited_script)
                page.activate(adopt_button)
                self.wait_accessible(page, "這份預覽已過期。請依目前草稿與設定重新製作預覽。", ("StaticText",))
                if self.evidence_dir is not None:
                    self.save("stale-preview-rejected.png", page.screenshot())
                self.record("ui-stale-preview-invites-retake", testId=draft.test_id, previewId=id_of(stale))
        except Blocked as error:
            self.ui_blocks.add(str(error))
            self.update_script(other_tab, edited_script)
        require(other_tab.revision != draft.revision, "second editor did not advance the draft revision")
        self.adopt(draft, stale, state=old_state, denied=("conflict", "custom_report_preview_stale"))
        self.adopt(other_tab, stale, denied=("custom_report_preview_stale",))
        require(self.version(draft, old_version)["hasCustomReport"] is True, "draft edit erased the prior version's published configuration")
        run_id = self.manual_run(draft, {"versionId": old_version})
        report = self.formal_report(draft, self.done(run_id), old_version, ["submit-before"])
        require(report.index["items"][0]["title"] == original[0]["title"], "old version is reading draft report settings")
        self.record("stale-adoption-denied-and-version-preserved", testId=draft.test_id,
                    previewId=id_of(stale), versionId=old_version, runId=run_id)

    def r4(self):
        plain = self.new_draft("R4 on off on")
        self.validate(plain)
        self.decide(plain, "confirm_behavior")
        self.decide(plain, "skip")
        old_version = self.publish(plain)
        draft = self.open_draft(plain.test_id)
        self.update_script(draft, synthetic_script() + "\n// configured version\n")
        version_id = self.publish_configured(draft, capture_items())
        versions = self.api.api("GET", draft.path + "/versions?view=summary")["items"]
        version_flags = {entry["id"]: entry["hasCustomReport"] for entry in versions}
        require(version_flags[version_id] is True and version_flags[old_version] is False, "version list misstates report configuration")
        denied = self.api.api("POST", draft.path + "/runs", {"versionId": old_version, "customReport": True}, codes=(409,))
        require(error_code(denied) == "custom_report_not_configured", "unconfigured version accepted explicit custom evidence")

        attempts = []
        selections = {}
        for label, version, chosen, enabled in (
            ("default-on", version_id, None, True),
            ("explicit-off", version_id, False, False),
            ("explicit-on", version_id, True, True),
            ("old-version", old_version, None, False),
        ):
            body = {"versionId": version}
            if chosen is not None:
                body["customReport"] = chosen
            run_id = self.manual_run(draft, None if label == "default-on" else body)
            run = self.done(run_id)
            require(run["versionId"] == version and run["customReportEnabled"] is enabled, f"{label}: incorrect Run snapshot")
            basic_report = run.get("reportUrl")
            require(isinstance(basic_report, str) and basic_report, f"{label}: basic report URL is absent")
            self.api.html(basic_report)
            if enabled:
                report = self.formal_report(draft, run, version, ["submit-before", "submit-after"])
                attempts.append(report.index["attemptId"])
                require(len(report.images) == 2, f"{label}: Run did not own two screenshots")
            else:
                require(not run.get("customReportUrl") and not run.get("customReportStatus"), f"{label}: report metadata leaked to a disabled Run")
                require(not ({"custom-report.html", "custom-report.json"} & self.artifact_names(run_id)), f"{label}: disabled Run collected custom evidence")
            selections[run_id] = enabled
            self.record(label, testId=draft.test_id, runId=run_id, versionId=version, customReportEnabled=enabled)
        require(len(selections) == 4 and len(set(attempts)) == 2, "manual runs reused an evidence attempt")
        history = {run["id"]: run for run in self.history(draft)}
        for run_id, enabled in selections.items():
            require(history[run_id]["customReportEnabled"] is enabled, "formal Run history lost the per-Run report toggle")
        self.observe_run_controls(draft, version_id, old_version, selections)

    def r5(self):
        target = self.kit_url("targetUrl")
        draft = self.new_draft("R5 incomplete evidence", target=target)
        self.control("scenarioUrl", {"mode": "normal"})
        version_id = self.publish_configured(draft, capture_items(include_later=True))

        with self.scenario("assertion-fail"):
            failed_id = self.manual_run(draft)
            failed = self.done(failed_id, "failed")
        require(failed["customReportStatus"] == "partial", "failing test did not preserve a partial report")
        report = self.evidence(failed_id, report_url=failed.get("customReportUrl"))
        self.verify_index(report.index, failed_id, draft.test_id, status="partial", names=["submit-before", "submit-after", "later"])
        items = {item["id"]: item for item in report.index["items"]}
        failed_step = next(step for step in report.index["steps"] if step["stepId"] == "submit-order")
        require(failed_step["status"] == "failed" and failed_step.get("error"), "report omitted failed step/reason")
        require(failed_step.get("assertion") == {"expected": "99", "actual": "42"}, "report lost actual assertion values")
        require("submit-before" in report.images and items["submit-before"]["status"] == "complete", "pre-failure evidence was lost")
        require(items["submit-after"]["reason"] == "step_failed" and items["later"]["status"] == "not_run"
                and items["later"]["reason"] == "step_not_run" and "later" not in report.images,
                "report did not distinguish the failed step from the unexecuted step")
        self.record("assertion-failure", testId=draft.test_id, runId=failed_id)

        missing = self.new_draft("R5 missing highlight", target=target)
        self.prepare(missing, capture_items())
        with self.scenario("missing-target"):
            preview = self.preview(missing)
        require(preview["runStatus"] == "succeeded" and preview["status"] == "partial", "missing highlight was treated as test failure or complete evidence")
        preview_run = id_of(preview, "evidenceRunId")
        partial = self.evidence(preview_run, report_url=preview.get("reportUrl"), index_url=preview.get("indexUrl"))
        self.verify_index(partial.index, preview_run, missing.test_id, status="partial", names=["submit-before", "submit-after"])
        after = partial.index["items"][1]
        require(after["status"] == "partial" and after["reason"] == "highlight_not_found" and "submit-after" in partial.images,
                "missing highlight did not retain the screenshot and explain the missing element")
        self.adopt(missing, preview, denied=("custom_report_preview_incomplete",))
        self.record("missing-target-prevented-adoption", testId=missing.test_id, runId=preview_run, previewId=id_of(preview))

        with self.scenario("hold"):
            cancelled_id = self.manual_run(draft)
            self.poll("running cancellation fixture", lambda: self.run(cancelled_id), lambda read: read["status"] == "running")
            self.api.api("POST", f"/runs/{cancelled_id}/cancel", {}, codes=(200, 202))
            cancelled = self.done(cancelled_id, "cancelled")
        require(cancelled["customReportStatus"] in {"partial", "unavailable"}, "cancelled run incorrectly claims complete report evidence")
        artifacts = self.artifact_names(cancelled_id)
        require(cancelled["customReportStatus"] != "unavailable" or not {"custom-report.html", "custom-report.json"} & artifacts,
                "unavailable status contradicts saved report artifacts")
        if "custom-report.json" in artifacts:
            index = self.api.api("GET", f"/runs/{cancelled_id}/artifacts/custom-report.json")
            self.verify_index(index, cancelled_id, draft.test_id, status="partial")
            require(not any(item["stepId"] == "later-step" and item.get("artifact") for item in index["items"]),
                    "cancelled Run includes evidence after the held step")
            for item in index["items"]:
                if item.get("artifact"):
                    require(item["artifact"] in artifacts, "cancelled index references unsaved evidence")
        self.record("cancelled-evidence", runId=cancelled_id, customReportStatus=cancelled["customReportStatus"])

        self.control("faultUrl", {"artifact": "custom-report.html"})
        upload_id = self.manual_run(draft)
        upload = self.done(upload_id)
        artifacts = self.artifact_names(upload_id)
        require(upload["customReportStatus"] == "partial" and not upload.get("customReportUrl"),
                "HTML upload failure did not surface separately from a successful test")
        require("custom-report.json" in artifacts and "custom-report.html" not in artifacts, "one-shot fixture dropped the wrong attachment")
        index = self.api.api("GET", f"/runs/{upload_id}/artifacts/custom-report.json")
        self.verify_index(index, upload_id, draft.test_id, names=["submit-before", "submit-after", "later"])
        require(index["testStatus"] == "succeeded", "upload failure changed the test outcome recorded by the Worker")
        recovered = self.manual_run(draft)
        self.formal_report(draft, self.done(recovered), version_id, ["submit-before", "submit-after", "later"])
        self.record("upload-failure-and-next-run-recovery", runId=upload_id, nextRunId=recovered)

    def r6(self):
        draft = self.new_draft("R6 replay and scope")
        self.prepare(draft, capture_items())
        before = {id_of(run) for run in self.history(draft, "editing")}
        preview = self.preview(draft, replay=True)
        run_id = id_of(preview, "evidenceRunId")
        report = self.ready_preview(draft, preview, ["submit-before", "submit-after"])
        after = {id_of(run) for run in self.history(draft, "editing")}
        require(after - before == {run_id}, "replayed preview created a second Run")
        if not self.config.get("otherHeaders"):
            raise Blocked("R6 requires a distinct synthetic QA identity for the other Workspace")
        self.other.api("GET", f"/workspaces/{self.other_workspace}")
        png = report.index["items"][0]["artifact"]
        for suffix in ("", "/custom-report.html", "/custom-report.json", "/" + png):
            path = f"/api/runs/{run_id}/artifacts{suffix}"
            if suffix == "/custom-report.html":
                self.api.html(path)
            else:
                self.api.send("GET", path)
            self.other.send("GET", path, codes=(404,))
        self.record("other-workspace-denied", testId=draft.test_id, runId=run_id, denied=404)

        token = self.agent_token()
        headers = {"Authorization": "Bearer " + token}
        if origin := self.api.headers.get("Origin"):
            headers["Origin"] = origin
        agent = Http(self.api.origin, headers, self.ca_file)
        decision = self.change(draft, "POST", "/decision", {"action": "confirm_behavior"}, actor=agent, codes=(403,))
        require(error_code(decision) == "forbidden", "Agent credentials can record human QA confirmation")
        previous = self.state(draft)
        self.adopt(draft, preview, actor=agent, denied=("forbidden",))
        require(self.state(draft) == previous, "Agent adoption changed the QA report state")
        adoption_body, adoption_state, original_adoption = self.adopt(draft, preview, replay=True)
        versions = self.api.api("GET", draft.path + "/versions?view=summary")["items"]
        require(not versions, "adopting a preview published a version without the QA publication step")
        version_id = self.publish(draft, preview)
        require(self.change(draft, "POST", "/adopt", adoption_body, state=adoption_state) == original_adoption,
                "publication prevented replay of the original adoption receipt")
        self.record("preview-and-adoption-replayed-agent-denied", previewId=id_of(preview), runId=run_id, versionId=version_id)

    def r7(self):
        draft = self.new_draft("R7 summary only")
        version_id = self.publish_configured(draft, [])
        require(self.version(draft, version_id)["hasCustomReport"] is True, "summary-only settings were treated as no report")
        run_id = self.manual_run(draft)
        report = self.formal_report(draft, self.done(run_id), version_id, [])
        require(not report.images, "summary-only report asked for a screenshot")
        self.record("summary-only-adopted", testId=draft.test_id, runId=run_id, versionId=version_id)

        abandoned = self.new_draft("R7 abandon preview")
        self.prepare(abandoned, [])
        discarded_preview = self.preview(abandoned)
        self.ready_preview(abandoned, discarded_preview, [])
        self.decide(abandoned, "discard")
        state = self.state(self.open_draft(abandoned.test_id))
        require(state["decision"] == "skip", "discard did not persist as skipped")
        version_id = self.publish(abandoned)
        require(self.version(abandoned, version_id)["hasCustomReport"] is False, "discard did not allow plain publication")
        self.record("discarded-then-published-plain", testId=abandoned.test_id, versionId=version_id)

    def publish_configured(self, draft, items):
        self.prepare(draft, items)
        preview = self.preview(draft)
        report = self.ready_preview(draft, preview, [item["id"] for item in items])
        require(len(report.images) == sum("capture" in item for item in items), "ready preview has incorrect capture count")
        self.adopt(draft, preview)
        return self.publish(draft, preview)

    def agent_token(self):
        if not self.agent_bearer:
            result = self.admin.api("POST", f"/workspaces/{self.workspace}/agent-tokens", {"name": self.tag}, codes=(201,))
            self.agent_bearer = result["token"]
        return self.agent_bearer

    @contextmanager
    def author_route(self, engine, profile=None):
        work = f"/workspaces/{self.workspace}"

        def set_engine(value):
            current = self.admin.api("GET", work)
            if current["authorEngine"] != value:
                self.admin.api("PATCH", work + "/author-engine", {"revision": current["revision"], "authorEngine": value})

        def set_profile(value, skills):
            current = self.admin.api("GET", work + "/agent-runtime")
            selection = current["selection"]
            if selection["profileId"] != value or selection.get("skillProfiles", {}) != skills:
                updated = self.admin.api("PATCH", work + "/agent-runtime", {
                    "revision": current["revision"], "profileId": value, "skillProfiles": skills,
                })
                require(updated["selection"]["profileId"] == value, "fixture did not select the requested runtime profile")

        with ExitStack() as restore:
            original_engine = self.admin.api("GET", work)["authorEngine"]
            if original_engine != engine:
                set_engine(engine)
                restore.callback(set_engine, original_engine)
            if profile is not None:
                original = self.admin.api("GET", work + "/agent-runtime")["selection"]
                set_profile(profile, {})
                restore.callback(set_profile, original["profileId"], original.get("skillProfiles", {}))
            yield

    def author(self, draft, instruction):
        result = self.api.api("POST", draft.path + "/messages", {**draft.edit_body(), "content": instruction}, codes=(202,))
        return id_of(result["run"])

    def mcp_call(self, token, tool, arguments, *, denial=False):
        call_id = str(uuid4())
        envelope = {"jsonrpc": "2.0", "id": call_id, "method": "tools/call", "params": {"name": tool, "arguments": arguments}}
        headers = {"Authorization": "Bearer " + token, "Accept": "application/json, text/event-stream"}

        def send():
            result = self.unauthenticated.send("POST", "/mcp", envelope, headers=headers, codes=(200, 429))
            if result.status == 429:
                return None
            if result.headers.get_content_type() == "text/event-stream":
                for line in result.body.decode("utf-8").splitlines():
                    if line.startswith("data:"):
                        candidate = json.loads(line[5:])
                        if candidate.get("id") == call_id:
                            return candidate
                raise AssertionError(f"MCP {tool} did not return a matching event")
            return result.json()

        reply = self.poll("MCP admission", send, lambda result: result is not None, seconds=12)
        require(reply.get("id") == call_id and "result" in reply, f"MCP {tool} returned no tool receipt")
        result = reply["result"]
        output = result.get("structuredContent") or {}
        code = error_code(output)
        rejected = bool(result.get("isError")) or code == "tool_unavailable"
        require(rejected == denial, f"MCP {tool}: expected {'denial' if denial else 'allow'}, got {code or rejected}")
        return output

    def prepare_agent(self, draft):
        self.validate(draft)
        self.decide(draft, "confirm_behavior")
        self.decide(draft, "configure")

    def agent_settings(self, marker):
        return {"schemaVersion": 1, "items": [
            {"id": "probe", "stepId": "submit-order", "timing": "after", "title": "CR QA " + marker},
        ]}

    def claim_author(self, token, draft, instruction):
        run_id = self.author(draft, instruction)
        params = {"requestId": str(uuid4())}
        task = self.poll("MCP queued claim", lambda: self.mcp_call(token, "task_claim", params).get("task"), bool)
        require(id_of(task, "runId") == run_id, "fixture returned an unrelated author task")
        require(self.run(run_id)["authorEngine"] == "external", "queued MCP claim did not produce an external author Run")
        return task

    def interactive_draft(self, token):
        draft = self.new_draft("MCP interactive", seed_script=False)
        script = synthetic_script()
        with self.author_route("external"):
            task = self.claim_author(token, draft, "請撰寫可以驗證合成訂單與總額的 Playwright 測試。")
            bound = {key: id_of(task, key) for key in ("runId", "attemptId", "leaseId")}
            self.mcp_call(token, "task_submit", {**bound, "submitId": str(uuid4()), "output": {
                "message": "已提供合成訂單測試腳本。", "script": script, "requestValidation": False,
            }})
            self.done(bound["runId"])
        saved = self.api.api("GET", draft.path + "/draft")
        require(saved["scriptOrigin"] == "ai" and saved["script"] == script,
                "public author flow did not save the AI-sourced synthetic script required for MCP interaction")
        draft.revision = saved["revision"]
        return draft

    def mcp_entry(self, interactive):
        token = self.agent_token()
        draft = self.interactive_draft(token) if interactive else self.new_draft("MCP claim")
        with self.author_route("builtin" if interactive else "external"):
            self.prepare_agent(draft)
            if interactive:
                current = self.open_draft(draft.test_id)
                require(current.session_id == draft.session_id and current.revision == draft.revision,
                        "reopening the Test changed the interactive editing session or draft revision")
                require(isinstance(current.context_revision, int), "editing session did not expose contextRevision")
                params = {
                    "requestId": str(uuid4()), "testId": draft.test_id, "editingSessionId": draft.session_id,
                    "revision": draft.revision, "contextRevision": current.context_revision,
                    "instruction": "請協助設定這個合成訂單測試的客製報告。",
                }
                task = self.poll("MCP interactive author", lambda: self.mcp_call(token, "author_start", params).get("task"), bool)
            else:
                task = self.claim_author(token, draft, "請協助設定這個合成訂單測試的客製報告。")
            run_id = id_of(task, "runId")
            bound = {key: id_of(task, key) for key in ("runId", "attemptId", "leaseId")}

            def tool(name, arguments, denial=False):
                return self.mcp_call(token, "task_tool_call", {
                    **bound, "callId": str(uuid4()), "name": name, "arguments": arguments,
                }, denial=denial)

            before = self.state(draft)
            settings = self.agent_settings(self.tag + ("-interactive" if interactive else "-claim"))
            tool("propose_custom_report", {"stateRevision": before["stateRevision"], "settings": settings})
            after = self.state(draft)
            require(after.get("candidate") == settings and after["stateRevision"] != before["stateRevision"],
                    "MCP allowed tool did not save the proposed synthetic settings")
            self.record("propose-allowed", tool="propose_custom_report", testId=draft.test_id, runId=run_id)
            before_runs = {id_of(run) for run in self.history(draft, "editing")}
            denied = tool("request_custom_report_preview", {
                "stateRevision": after["stateRevision"], "requestId": str(uuid4()),
            }, denial=True)
            require(error_code(denied) in (None, "tool_unavailable", "history_unavailable"), "unexpected MCP preview rejection")
            require(self.state(draft) == after, "denied MCP preview request mutated QA state")
            require({id_of(run) for run in self.history(draft, "editing")} == before_runs,
                    "denied MCP preview request changed editing Run history")
            self.record("unapproved-preview-denied", tool="request_custom_report_preview", runId=run_id)
            self.mcp_call(token, "task_submit", {**bound, "submitId": str(uuid4()), "output": {
                "message": "合成客製報告驗收已完成。", "requestValidation": False,
            }})
            self.done(run_id)

    def managed_entry(self, engine):
        profile = self.config.get("agentProfiles", {}).get(engine, engine)
        with self.author_route("builtin", profile):
            draft = self.new_draft(engine)
            self.prepare_agent(draft)
            before = self.state(draft)
            allow_marker = uuid4().hex
            settings = self.agent_settings(allow_marker)
            allowed = self.author(draft, "請提出合成客製報告設定。\nQA-CR-ALLOW " + json.dumps({
                "stateRevision": before["stateRevision"], "settings": settings, "marker": allow_marker,
            }))
            allowed_run = self.done(allowed)
            after = self.state(draft)
            require(after.get("candidate") == settings and after["stateRevision"] != before["stateRevision"],
                    f"{engine}: agent proposal did not update the QA report candidate")
            self.record("proposal-updated-candidate", profileId=profile, testId=draft.test_id, runId=allowed, marker=allow_marker)

            before_runs = {id_of(run) for run in self.history(draft, "editing")}
            deny_marker = uuid4().hex
            denied = self.author(draft, "請檢查尚未獲 QA 授權的合成試跑。\nQA-CR-DENY " + json.dumps({
                "stateRevision": after["stateRevision"], "requestId": str(uuid4()), "marker": deny_marker,
            }))
            denied_run = self.done(denied, ("succeeded", "failed"))
            require(self.state(draft) == after, f"{engine}: denied preview changed QA report state")
            after_runs = {id_of(run) for run in self.history(draft, "editing")}
            require(before_runs <= after_runs <= before_runs | {denied}, f"{engine}: denied preview changed editing Run history")
            self.record("preview-request-no-side-effects", profileId=profile, runId=denied, marker=deny_marker,
                        authorRunStatus=denied_run["status"])

            self.verify_managed_receipt(allowed_run, profile, allow_marker, "allow")
            self.record("propose-allowed", tool="propose_custom_report", profileId=profile, testId=draft.test_id, runId=allowed)
            receipt = self.verify_managed_receipt(denied_run, profile, deny_marker, "deny")
            denial = {"denialCode": receipt["errorCode"]} if receipt.get("errorCode") else {"toolAdvertised": False}
            self.record("unapproved-preview-denied", tool="request_custom_report_preview", profileId=profile, runId=denied,
                        authorRunStatus=denied_run["status"], **denial)

    def verify_managed_receipt(self, run, profile, marker, outcome):
        require(run["authorEngine"] == "builtin", "managed author Run did not use the managed engine")
        url = self.kit_url("modelProbeUrl")
        probe = Http(origin_of(url), self.config.get("fixtureHeaders"), self.ca_file)
        path = url + ("&" if urlsplit(url).query else "?") + urlencode({"marker": marker})

        def receipt():
            response = probe.send("GET", path, codes=(200, 404))
            if response.status != 200:
                return None
            observed = response.json()
            if observed.get("outcome") == "request_observed" and (outcome == "allow" or run["status"] != "failed"):
                return None
            return observed

        try:
            result = self.poll("synthetic provider tool receipt", receipt, bool, seconds=min(self.timeout, 20))
        except AssertionError as error:
            raise Blocked(f"{profile} {outcome} synthetic provider receipt for {marker}: {error}") from error
        tool = "propose_custom_report" if outcome == "allow" else "request_custom_report_preview"
        require(result.get("marker") == marker and result.get("profileId") == profile and result.get("tool") == tool,
                "synthetic provider receipt points to a different marker, profile or tool")
        if model := self.config.get("agentModels", {}).get(profile):
            require(result.get("model") == model, "synthetic provider received the wrong profile model alias")
        if outcome == "allow":
            require(result.get("outcome") == "allow", "synthetic provider did not observe the allowed proposal result")
        elif code := result.get("errorCode"):
            require(result.get("outcome") == "deny" and code in {"history_unavailable", "tool_unavailable", "tool_failed"},
                    "provider did not observe the preview authorization denial")
        else:
            tools = result.get("tools")
            require(result.get("outcome") == "request_observed" and result.get("toolAdvertised") is False and isinstance(tools, list)
                    and all(isinstance(name, str) for name in tools) and tool not in tools and run["status"] == "failed",
                    "provider did not observe the unadvertised preview tool and an author refusal")
            progress = run.get("progressEvents")
            require(isinstance(progress, list) and all(isinstance(event, str) for event in progress),
                    "author refusal has no public progress evidence")
            model = [event for event in progress if event.startswith("author:model:")]
            require(any(event.endswith(":started") for event in model) and any(event.endswith(":failed") for event in model)
                    and not any(event.startswith("author:tool:") for event in progress),
                    "author refusal did not stop prior to tool execution")
        return result


CASES = {
    "R1": "r1",
    "R2": "r2",
    "R3": "r3",
    "R4": "r4",
    "R5": "r5",
    "R6": "r6",
    "R7": "r7",
    "builtin": "managed_entry",
    "vercel": "managed_entry",
    "pi": "managed_entry",
    "mcp-interactive": "mcp_entry",
    "mcp-claim": "mcp_entry",
}


def main():
    parser = argparse.ArgumentParser(
        description=__doc__.splitlines()[0],
        epilog=("Config keys: synthetic=true, apiOrigin, workspaceId, otherWorkspaceId, qaHeaders, otherHeaders. "
                "R1/R4 UI: uiOrigin and existing Chrome + Node. "
                "R5: targetUrl, scenarioUrl, faultUrl. Managed entries: modelProbeUrl. "
                "Optional: caFile, adminHeaders, agentToken, agentProfiles, agentModels, fixtureHeaders, uiHeaders, "
                "ui, uiIgnoreHttpsErrors, browserExecutable, browserCdpUrl. Each run creates fresh synthetic Tests."),
    )
    parser.add_argument("--config", type=Path, help="JSON provided for the isolated synthetic fixture")
    parser.add_argument("--case", choices=CASES, action="append", help="run only the selected acceptance case (repeatable)")
    parser.add_argument("--list", action="store_true", help="list cases without accessing a fixture")
    parser.add_argument("--timeout", type=int, default=120, help="maximum seconds per Run/preview wait (default: 120)")
    parser.add_argument("--evidence-dir", type=Path, help="optional directory for synthetic indexes, PNGs, and UI screenshots")
    args = parser.parse_args()
    if args.list:
        print("\n".join(CASES))
        return 0
    if not args.config or args.timeout < 1:
        parser.error("supply --config and a positive --timeout")

    try:
        config = json.loads(args.config.read_text(encoding="utf-8"))
        for key in ("caFile", "browserExecutable"):
            if config.get(key):
                config[key] = str(args.config.parent / config[key])
        check = Acceptance(config, args.timeout, args.evidence_dir)
        check.api.send("GET", "/readyz")
        check.api.api("GET", f"/workspaces/{check.workspace}")
    except (AssertionError, AttributeError, KeyError, OSError, ValueError) as error:
        emit("setup", "blocked", reason=str(error))
        return 2

    selected = list(dict.fromkeys(args.case or CASES))
    counts = {"pass": 0, "fail": 0, "blocked": 0}
    emit("setup", "ready", runTag=check.tag, workspaceId=check.workspace, cases=selected)
    for name in selected:
        check.case = name
        check.ui_blocks.clear()
        status = "pass"
        reason = None
        try:
            method = getattr(check, CASES[name])
            if name in {"builtin", "vercel", "pi"}:
                method(name)
            elif name.startswith("mcp-"):
                method(name == "mcp-interactive")
            else:
                method()
            if check.ui_blocks:
                raise Blocked("; ".join(sorted(check.ui_blocks)))
        except Blocked as error:
            status, reason = "blocked", str(error)
        except (AssertionError, AttributeError, KeyError, IndexError, OSError, TypeError, ValueError, zlib.error) as error:
            status, reason = "fail", f"{type(error).__name__}: {error}"
        counts[status] += 1
        emit(name, status, **({"reason": reason} if reason else {}))
    emit("summary", "complete", **counts)
    return 1 if counts["fail"] else 2 if counts["blocked"] else 0


if __name__ == "__main__":
    raise SystemExit(main())
