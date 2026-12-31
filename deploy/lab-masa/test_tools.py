import contextlib
import datetime as dt
import io
import json
import sys
import tempfile
import unittest
import uuid
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent/"scripts"))
import bundle
import checks
import provision
import operations
from database import Database


class Commands(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        self.ws = str(uuid.uuid4())

    def test_provision_twice(self):
        source = str(uuid.uuid4())
        cfg = dict(CORGI_SOURCE_ID=source, CORGI_PARENT="demo", WORKSPACE=self.ws, MANAGER_ID="fixture")
        manager = "/api/admin/managers/manager:fixture"
        node = dict(id="manager:fixture", workspaceIds=[], revision=1)
        path = "/api/workspaces/"+self.ws+"/corgi-link"
        aliases = ["workspace-setup", "qa-author"]
        link = dict(workspaceId=self.ws, sourceId=source, externalProjectId="whippet-"+self.ws,
                    projectId="child", status="available",
                    aliases=[dict(name=a, available=True) for a in aliases])
        report = dict(ok=True, projectId="demo", checks=[
            dict(check=a, status="ok") for a in ["ListAgents", *aliases, "JWKS"]])
        writes = []

        def request(config, url, method="GET", body=None):
            if method == "GET":
                return {manager: node, path: {"link": link}}[url]
            self.assertEqual(method, "POST")
            if url == "/api/admin/agent-sources/"+source+"/diagnose":
                return report
            writes.append(url)
            if url == path+"/reconcile":
                uuid.UUID(body["requestId"])
                return {"link": link}
            self.assertEqual(url, manager+"/actions/assign")
            self.assertEqual(body, dict(revision=1, workspaceIds=[self.ws]))
            node.update(body)

        with patch.object(provision, "api", request), contextlib.redirect_stdout(io.StringIO()):
            provision.provision(cfg, False)
            self.assertFalse(writes)
            provision.provision(cfg, True)
            provision.provision(cfg, True)
            self.assertEqual(writes, [path+"/reconcile", manager+"/actions/assign", path+"/reconcile"])
            writes.clear()
            for obj, key, value in [(node, "workspaceIds", ["another"]), (node, "workspaceIds", None),
                                    (report, "ok", False), (report["checks"][-1], "status", "failed"),
                                    (link, "sourceId", "other"), (link, "status", "archived")]:
                with self.subTest(key=key), patch.dict(obj, {key: value}), self.assertRaises(ValueError):
                    provision.provision(cfg, True)
            self.assertFalse(writes)
            with patch.dict(link["aliases"][1], available=False), self.assertRaises(ValueError):
                provision.provision(cfg, False)
            provision.provision(dict(WORKSPACE=self.ws, MANAGER_ID="fixture"), True)
            self.assertFalse(writes)

    def test_snapshot_includes_server_module(self):
        bundle.freeze(self.root, "HEAD", True)
        for name in ("services/server/go.mod", "services/server/go.sum", "services/server/Dockerfile",
                     "runtimes/worker/skills/test-author/SKILL.md", "contracts/tools/registry.json",
                     "contracts/tools/interactive-v1.json", "LICENSE", "NOTICE",
                     "apps/web/LICENSE", "apps/web/NOTICE"):
            self.assertTrue((self.root/name).is_file(), name)

    def test_migration_bundle(self):
        source = bundle.ROOT/"services/server/db/migration"
        for count in (1, 2, 3, 4):
            folder = self.root/str(count)
            folder.mkdir()
            for name in bundle.MIGRATIONS[:count]:
                (folder/name).write_bytes((source/name).read_bytes())
            target = folder/"sql"
            hashes = bundle.package_sql(folder, target)
            self.assertIsInstance(hashes, str if count == 1 else dict)
            manifest = folder/"manifest.json"
            manifest.write_text(json.dumps(dict(sql=hashes)))
            trusted = bundle.sha(manifest)
            _, files = bundle.verified_manifest(folder, trusted)
            self.assertEqual([f.name for f in files], list(bundle.MIGRATIONS[:count]))
            for path in files:
                original = path.read_bytes()
                path.write_bytes(original+b" ")
                with self.assertRaises(ValueError):
                    bundle.verified_manifest(folder, trusted)
                path.write_bytes(original)
            extra = bundle.MIGRATIONS[count] if count < 4 else "V5__unknown.sql"
            (target/extra).touch()
            with self.assertRaises(ValueError):
                bundle.verified_manifest(folder, trusted)

    def test_migration_history(self):
        db = Database.__new__(Database)
        files = bundle.migration_files(bundle.ROOT/"services/server/db/migration")
        v1 = ["1", "SQL", "V1__schema.sql", True, -1803812396]
        v2 = ["2", "SQL", "V2__interactive_mcp.sql", True, -507970979]
        v3 = ["3", "SQL", "V3__interactive_execution.sql", True, 278282409]
        v4 = ["4", "SQL", "V4__message_notices.sql", True, -338473092]
        db.empty = True
        db.baseline(files)
        db.empty = False
        with patch.object(db, "query") as query:
            query.return_value = json.dumps([v1])
            db.baseline(files[:1], complete=True)
            db.baseline(files)
            with self.assertRaisesRegex(ValueError, "incomplete"):
                db.baseline(files, complete=True)
            query.return_value = json.dumps([v1, v2])
            db.baseline(files[:2], complete=True)
            db.baseline(files)
            query.return_value = json.dumps([v1, v2, v3])
            db.baseline(files[:3], complete=True)
            db.baseline(files)
            query.return_value = json.dumps([v1, v2, v3, v4])
            db.baseline(files, complete=True)
            with self.assertRaises(ValueError):
                db.baseline(files[:2])
            for rows in ([], [v2], [v1, v1], [v2, v1], [v1, ["3", *v2[1:]]],
                         [v1, [*v2[:3], False, v2[-1]]], [[*v1[:-1], 0], v2],
                         [v1, [*v2[:-1], 0]], [v1, v2, [*v3[:-1], 0]], [v1, v2, v3, v3],
                         [v1, v2, v4], [v1, v2, v3, [*v4[:-1], 0]]):
                query.return_value = json.dumps(rows)
                with self.subTest(rows=rows), self.assertRaises(ValueError):
                    db.baseline(files)

    def test_lab_ca_guard(self):
        ca = self.root/"ca.pem"
        ca.write_text("-----BEGIN CERTIFICATE-----\nsynthetic\nPRIVATE KEY")
        config = self.root/"lab.env"
        config.write_text(f"HOST={operations.socket.gethostname()}\nPROJECT=masa-qa\n"
                          f"ORIGIN=https://whippet.invalid\nCA={ca}\nCA_SHA256={operations.sha(ca)}\n")
        config.chmod(0o600)
        with self.assertRaisesRegex(ValueError, "public CA"):
            operations.execute(SimpleNamespace(config=config, command="doctor"))

    def test_doctor_codes_redaction(self):
        stamp = dt.datetime.now(dt.timezone.utc).isoformat()
        rows = [dict(component=c, checkedAt=stamp, status="healthy", reasonCode="ok",
                     extra="PRIVATE") for c in checks.COMPONENTS]
        with patch.object(checks, "api", return_value={"items": rows}):
            for status, reason, code in [("healthy","ok",0), ("warning","busy",1),
                                         ("blocked","offline",2), ("unknown","PRIVATE",2)]:
                rows[-1].update(status=status, reasonCode=reason)
                with contextlib.redirect_stdout(io.StringIO()) as output:
                    self.assertEqual(checks.doctor({}, True), code)
                self.assertNotIn("PRIVATE", output.getvalue())

    def test_smoke_assertions(self):
        cfg = dict(PRIVATE=str(self.root), TEST_WORKSPACE=self.ws, TEST_SITE="https://shop.invalid/",
                   WORKER_ORIGIN="https://worker.invalid")
        args = SimpleNamespace(confirm_write=True, workspace=self.ws, site=cfg["TEST_SITE"], operator="qa")
        live = {}
        def simulate(config, kind, req):
            good = req["case"] == "E01"
            reports = {}
            status = "succeeded" if good else "failed"
            test_id = str(uuid.uuid4())
            for role in (["verify", "formal"] if good else ["verify"]):
                ident = str(uuid.uuid4())
                reports[role] = dict(runId=ident, readable=True)
                if role == "verify":
                    reports[role]["taskId"] = "test"
                live["/api/runs/"+ident] = dict(id=ident, testId=test_id, status=status,
                    kind="validation" if role == "verify" else "run",
                    versionId=str(uuid.uuid4()) if role == "formal" else None,
                    reportUrl=f"/api/runs/{ident}/artifacts/report.html", workspaceId=self.ws)
            return dict(req, source=args.site, origin=cfg["WORKER_ORIGIN"], contentMatch=True,
                        status=status, actual=[[0,0],[1,60],[2,120 if good else 100]],
                        reports=reports, published=good, reclaimed=True)

        with patch.object(checks, "driver", simulate), patch.object(checks, "api", lambda c,p:live[p]):
            checks.smoke(cfg,args)
            self.assertEqual(len(live),3)
            def mismatched(c, path):
                row = live[path]
                return dict(row, testId=str(uuid.uuid4())) if row["kind"] == "run" else row
            with patch.object(checks, "api", mismatched), self.assertRaisesRegex(ValueError, "different test"):
                checks.smoke(cfg,args)
            args.site = "https://elsewhere.invalid/"
            with self.assertRaises(ValueError):
                checks.smoke(cfg,args)

    def test_reset_guards(self):
        db = Database.__new__(Database)
        db.db, db.empty = "whippet_test", False
        db.cfg = dict(PROJECT="masa-test", DEDICATED="no")
        args = SimpleNamespace(environment="masa-test", database=db.db, confirm="wrong")
        with self.assertRaisesRegex(ValueError, "confirmation"):
            db.reset(args)
        args.confirm = "ERASE-"+db.db
        with self.assertRaisesRegex(ValueError, "shared"):
            db.reset(args)

    def test_duplicate_manager(self):
        cfg = dict(PRIVATE=str(self.root), MANAGER_ID="fixture", JOURNAL=str(self.root),
                   SOCKET="/test.sock", RESOURCE="manager:fixture")
        path = self.root/"runner.env"
        path.write_text("MANAGER_TOKEN=test\nWHIPPET_AUTHOR_INTENT_API_KEY=test\n"
                        "WHIPPET_AUTHOR_INTENT_BASE_URL=https://example.invalid/v1\n"
                        "WHIPPET_AUTHOR_INTENT_MODEL=fixture\n")
        path.chmod(0o600)
        with patch.object(Path, "is_socket", return_value=True), patch.object(operations, "api",
                return_value={"id": cfg["RESOURCE"], "connection": "online"}):
            with self.assertRaisesRegex(ValueError, "duplicate"):
                operations.runner(cfg, None)
            path.write_text("MANAGER_TOKEN=test\n")
            with self.assertRaisesRegex(ValueError, "duplicate"):
                operations.runner(cfg, None)


if __name__ == "__main__":
    unittest.main()
