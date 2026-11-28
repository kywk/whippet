"""Exercise the two consumer scopes against a disposable local Gateway database."""

import json
import os
import uuid
from urllib.error import HTTPError
from urllib.request import Request, urlopen


def run():
    origin = "http://127.0.0.1:" + str(int(os.environ["GATEWAY_TEST_PORT"]))
    admin = os.environ["GATEWAY_ADMIN_TOKEN"]
    suffix = uuid.uuid4().hex[:10]
    pool = "shared-" + suffix
    node = "node-" + suffix
    policy = dict(workspace_ids=["qa"], capabilities=["read"], tools=[],
                  resource_pools=[pool], model_ids=[], max_concurrency=1,
                  model_request_budget=0)

    def call(method, path, token, expected, body=None):
        request = Request(origin + "/v1" + path, method=method, headers={
            "Authorization": "Bearer " + token, "Content-Type": "application/json",
            "X-Gateway-User-ID": "synthetic-reader",
        }, data=None if body is None else json.dumps(body).encode())
        try:
            response = urlopen(request, timeout=10)
        except HTTPError as error:
            response = error
        with response:
            raw = response.read()
            assert response.status == expected, (method, path, response.status, expected)
        return json.loads(raw) if raw else None

    projects = []
    for name in ["whippet", "recruitment"]:
        project = name + "-" + suffix
        route = "/admin/projects/" + project
        call("POST", "/admin/projects", admin, 201,
             dict(id=project, name=name, limits=policy, policy=policy))
        call("PUT", route + "/workspaces/qa", admin, 200, dict(name="QA", enabled=True))
        key = call("POST", route + "/keys", admin, 201,
                   dict(name="host", workspace_ids=["qa"]))["token"]
        projects.append((project, key))

    token = call("POST", "/admin/nodes", admin, 201, dict(
        id=node, name="Shared Worker", kind="worker", mode="managed",
        pool_id=pool, capacity=1, project_ids=[p for p, _ in projects]))["token"]
    route = "/nodes/" + node
    call("POST", route + "/register", token, 200, dict(capabilities=["read"], ready_model_ids=[]))
    tasks = []
    for project, key in projects:
        body = dict(workspace_id="qa", capability="read", input={"record":"synthetic"},
                    idempotency_key="read-1")
        task = call("POST", "/tasks", key, 202, body)["task_id"]
        assert call("POST", "/tasks", key, 202, body)["task_id"] == task
        tasks.append(task)
    first = call("POST", route + "/claim", token, 200, {"request_id":"first"})["assignment"]
    assert first["task_id"] == tasks[0]
    call("POST", route + "/claim", token, 204, {"request_id":"second"})
    for index, (_, key) in enumerate(projects):
        call("GET", "/tasks/" + tasks[1-index], key, 404)
        call("POST", "/tasks/" + tasks[1-index] + "/cancel", key, 404)
    queued = call("GET", "/tasks/" + tasks[1], projects[1][1], 200)
    assert queued["status"] == "queued"
    assignment = first
    for index, task in enumerate(tasks):
        assert assignment["task_id"] == task
        completed = call("POST", route + "/attempts/" + assignment["attempt_id"] + "/finish",
                         token, 200, dict(lease_version=assignment["lease_version"],
                                          status="succeeded", reclaimed=True, result_ref="synthetic-result"))
        assert completed["status"] == "succeeded"
        if index == 0:
            assignment = call("POST", route + "/claim", token, 200,
                              {"request_id":"second"})["assignment"]
    print(json.dumps(dict(tasks=tasks, node=node, waiting_reason=queued.get("reason_code"))))


if __name__ == "__main__":
    run()
