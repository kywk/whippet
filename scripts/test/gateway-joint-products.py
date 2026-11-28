"""Coordinate two already-started, isolated host acceptance fixtures against one pool."""

import argparse
import json
import os
import subprocess
import time
import uuid
from pathlib import Path
from urllib.error import HTTPError
from urllib.parse import quote, urlsplit
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def loopback(origin):
    parts = urlsplit(origin)
    if parts.scheme != "http" or parts.hostname != "127.0.0.1" or not parts.port or parts.username or parts.path:
        raise ValueError("expected an isolated loopback origin")
    return origin


def wait_for(check, seconds, name):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        value = check()
        if value:
            return value
        time.sleep(0.2)
    raise RuntimeError("timed out waiting for " + name)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--gateway", required=True, type=loopback)
    parser.add_argument("--admin-file", required=True, type=Path)
    parser.add_argument("--recruitment-info", required=True, type=Path,
                        help="JSON emitted by the Recruitment fixture with --serve --hold-model")
    parser.add_argument("--before-author-ready-file", required=True, type=Path)
    parser.add_argument("--start-author-file", required=True, type=Path)
    parser.add_argument("--node", required=True, type=Path)
    args = parser.parse_args()
    info = json.loads(args.recruitment_info.read_text())
    state = Path(info["state_dir"])
    origin = loopback(info["origin"])
    if (state / "release-model").exists() or args.start_author_file.exists():
        raise ValueError("expected fresh fixtures")
    http = build_opener(ProxyHandler({}), NoRedirect())

    def call(url, bearer, method="GET", data=None):
        req = Request(url, method=method, headers={"Authorization": "Bearer " + bearer,
                      "Content-Type": "application/json"}, data=None if data is None else json.dumps(data).encode())
        with http.open(req, timeout=10) as resp:
            return json.load(resp)

    admin_token = args.admin_file.read_text().strip()
    def admin(path, method="GET", data=None):
        return call(args.gateway + "/v1/admin" + path, admin_token, method, data)

    pool = "/resource-pools/" + quote(info["pool_id"], safe="")
    admin(pool, "PUT", {"capacity": 1})
    node_id = "recruitment-joint-" + uuid.uuid4().hex[:10]
    registration = admin("/nodes", "POST", dict(id=node_id, name="Recruitment PoC",
        kind="worker", mode="managed", pool_id=info["pool_id"], capacity=1, project_ids=[info["project_id"]]))
    config = json.loads((state / "runtime.json").read_text())
    config["node_id"] = node_id
    config_path = state / "joint-node.json"
    config_path.write_text(json.dumps(config))
    owner_header = (state / "owner.headers").read_text().strip()
    owner = owner_header.removeprefix("Authorization: Bearer ")
    tasks_url = origin + "/api/agent-gateway/v1/workspaces/" + quote(info["workspace_id"], safe="") + "/tasks"
    env = os.environ | {"GW4_CALLBACK_TOKEN": (state / "callback-token").read_text().strip(),
                        "GATEWAY_NODE_TOKEN": registration["token"]}
    with (state / "joint-node.log").open("w") as log:
        worker = subprocess.Popen([args.node, "-config", config_path], env=env, stdout=log, stderr=log)
        try:
            wait_for(args.before_author_ready_file.is_file, 180, "Whippet setup")
            whippet = json.loads(args.before_author_ready_file.read_text())
            assert whippet["gatewayOrigin"] == args.gateway and whippet["poolId"] == info["pool_id"]
            assert whippet["nodeId"] != node_id and whippet["projectId"] != info["project_id"]
            project_tasks = "/tasks?project_id=" + quote(whippet["projectId"], safe="")
            prior = {task["task_id"] for task in admin(project_tasks)["tasks"]}
            recruitment_id = call(tasks_url, owner, "POST", dict(request_id=str(uuid.uuid4()),
                applicant_ref="synthetic-applicant", fields=["stage"]))["task_id"]
            wait_for((state / "model-waiting").is_file, 30, "Recruitment model call")
            assert admin(pool)["occupied_slots"] == 1
            args.start_author_file.touch()

            def queued_whippet():
                for task in admin(project_tasks)["tasks"]:
                    if task["task_id"] not in prior and task["status"] == "queued" and task.get("reason_code") == "capacity_exhausted":
                        return task
                return None
            queued = wait_for(queued_whippet, 25, "Whippet to queue behind Recruitment")
            (state / "release-model").touch()

            def completed_applicant():
                task = call(tasks_url + "/" + recruitment_id, owner)
                return task if task["status"] == "succeeded" else None
            result = wait_for(completed_applicant, 45, "authorized applicant result")
            assert result["applicant"] == {"stage":"S3"}

            def completed_author():
                items = admin(project_tasks)["tasks"]
                return next((t for t in items if t["task_id"] == queued["task_id"] and t["status"] == "succeeded"), None)
            finished = wait_for(completed_author, 180, "Whippet author result")
            for project, workspace, owner_id, foreign_task in (
                    (info["project_id"], info["workspace_id"], "GW4OWNER", finished["task_id"]),
                    (finished["project_id"], finished["workspace_id"], finished["user_id"], recruitment_id)):
                key_path = "/projects/" + quote(project, safe="") + "/keys"
                key = admin(key_path, "POST", {"name":"joint-scope-check", "workspace_ids":[workspace]})
                try:
                    url = args.gateway + "/v1/tasks/" + quote(foreign_task, safe="")
                    request = Request(url, headers={"Authorization":"Bearer " + key["token"],
                                                    "X-Gateway-User-ID":owner_id})
                    try:
                        with http.open(request, timeout=10):
                            raise AssertionError("foreign task visible")
                    except HTTPError as error:
                        if error.code != 404:
                            raise
                finally:
                    revoke = Request(args.gateway + "/v1/admin" + key_path + "/" + key["key"]["id"],
                                     method="DELETE", headers={"Authorization":"Bearer " + admin_token})
                    with http.open(revoke, timeout=10) as response:
                        assert response.status == 204
            print(json.dumps({"pool":info["pool_id"], "capacity":1, "recruitment_task":recruitment_id,
                              "queued_whippet_task":finished["task_id"], "queue_reason":queued["reason_code"]}))
        finally:
            (state / "release-model").touch()
            worker.terminate()
            try:
                worker.wait(timeout=12)
            except subprocess.TimeoutExpired:
                worker.kill()
                worker.wait()


if __name__ == "__main__":
    main()
