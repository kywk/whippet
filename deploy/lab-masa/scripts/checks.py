import datetime as dt
import json
import re
import uuid
from pathlib import Path

from bundle import require, run, sha
from operations import api

COMPONENTS = ("server", "db", "flyway", "storage", "vault", "corgi", "provider", "targets",
              "projectKey", "manager", "capacity", "worker", "site")
CODES = {"ok", "unavailable", "busy", "offline", "expiring", "expired", "timeout",
         "stale", "no_evidence"}


def doctor(cfg, as_json):
    try:
        rows = api(cfg, "/api/admin/health")["items"]
        items = {row["component"]: row for row in rows}
        require(len(items) == len(rows), "duplicate component")
    except Exception:
        items = {}
    output = []
    code = 0
    for name in COMPONENTS:
        row = items.get(name, {})
        status = row.get("status")
        reason = row.get("reasonCode")
        try:
            stamp = dt.datetime.fromisoformat(row["checkedAt"].replace("Z", "+00:00"))
            age = (dt.datetime.now(dt.timezone.utc)-stamp).total_seconds()
            if not 0 <= age <= 90:
                status, reason = "unknown", "stale"
        except (KeyError, ValueError, TypeError, AttributeError):
            status = None
        if status not in ("healthy", "warning", "blocked", "unknown") or reason not in CODES:
            status, reason = "unknown", "no_evidence"
        code = max(code, {"healthy": 0, "warning": 1}.get(status, 2))
        output.append(dict(component=name, status=status, reasonCode=reason))
    if as_json:
        print(json.dumps({"items": output}))
    else:
        for row in output:
            print(*row.values())
    return code


def driver(cfg, kind, payload):
    path = Path(cfg["PRIVATE"])/(kind+"-driver")
    require(not path.is_symlink() and not path.stat().st_mode & 0o077 and
            sha(path) == cfg[kind.upper()+"_SHA256"], "untrusted workstation adapter")
    return json.loads(run(path, data=json.dumps(payload).encode(), timeout=1800))


def smoke(cfg, args):
    require(args.confirm_write and args.workspace == cfg["TEST_WORKSPACE"] and
            args.site == cfg["TEST_SITE"] and re.fullmatch(r"[a-zA-Z0-9@_.-]{1,100}", args.operator),
            "test scope or operator")
    uuid.UUID(args.workspace)
    require(args.site.startswith("https://") and "?" not in args.site, "fixed TLS site")
    root = Path(cfg["PRIVATE"])
    for case, total in [("E01", 120), ("E10", 100)]:
        request = dict(case=case, workspace=args.workspace, site=args.site, operator=args.operator,
                       at=dt.datetime.now(dt.timezone.utc).isoformat(), nonce=uuid.uuid4().hex,
                       expected=[[0, 0], [1, 60], [2, 120]])
        with (root/"smoke.jsonl").open("a") as log:
            print(json.dumps(request), file=log)
        result = driver(cfg, "smoke", request)
        require(result["nonce"] == request["nonce"] and result["workspace"] == args.workspace and
                result["origin"] == cfg["WORKER_ORIGIN"] and result["source"] == args.site and
                result["contentMatch"] is True and result["reclaimed"] is True and
                result["expected"] == request["expected"] and
                result["actual"] == [[0, 0], [1, 60], [2, total]], "smoke evidence mismatch")
        require(result["published"] is (case == "E01") and
                result["status"] == ("succeeded" if case == "E01" else "failed"), "wrong outcome")
        require(set(result["reports"]) == ({"verify", "formal"} if case == "E01" else {"verify"}),
                "report types")
        test_id = None
        for role, report in result["reports"].items():
            ident = str(uuid.UUID(report["runId"]))
            live = api(cfg, "/api/runs/"+ident)
            require(live["id"] == ident and live["workspaceId"] == args.workspace and
                    live["status"] == result["status"] and
                    live.get("reportUrl") == f"/api/runs/{ident}/artifacts/report.html" and
                    report["readable"] is True, "live report missing")
            if test_id is None:
                test_id = str(uuid.UUID(live["testId"]))
            require(live["testId"] == test_id, "different test")
            if role == "formal":
                # Published runs use the local queue, with no Corgi task.
                require(live["kind"] == "run" and live.get("versionId"), "missing published version")
            else:
                require(live["kind"] == "validation" and report.get("taskId"), "missing validation task")
        print(case, "verified")
