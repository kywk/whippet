"""Reconcile one dedicated Lab project. Never impersonate a release reviewer."""
import datetime as dt
import json
import re
import uuid
from pathlib import Path

from bundle import require
from operations import api, private, provider_connected


def provision(cfg, apply):
    root = Path(cfg["PRIVATE"])
    plan = json.loads(private(root/"desired.json"))
    workspace = str(uuid.UUID(cfg["WORKSPACE"]))
    for key in ("CORGI_WORKSPACE", "CORGI_PROJECT", "POOL", "NODE", "PROVIDER", "MANAGER_ID",
                "AUTHOR", "BROWSER"):
        require(re.fullmatch("[a-zA-Z0-9_-]+", cfg[key]), "invalid resource ID")
    ws, project = cfg["CORGI_WORKSPACE"], cfg["CORGI_PROJECT"]
    require(project.startswith("whippet-") and cfg["DEDICATED_PROJECT"] == ws+"/"+project,
            "dedicated project required")
    base = "/v1/admin/workspaces"
    w = base+"/"+ws
    p = w+"/projects/"+project
    pair = dict(workspace_id=ws, project_id=project)
    target = dict(**pair, node_id=cfg["NODE"], model_route="gateway",
                  runtime_capabilities=["layered_load"])
    keypath = root/"issued-key.json"
    require(plan["projectKey"]["environment"] == "non_prod" and
            plan["publication"]["revision"] > 0 and cfg["AUTHOR"] != cfg["BROWSER"], "invalid plan")

    def get(path):
        return api(cfg, path, corgi=True, missing=True)

    def change(label, current, wanted, write, read):
        def matches(value):
            return value is not None and all(value.get(k) == v for k, v in wanted.items())
        if matches(current):
            return
        print(label, "create" if current is None else "change", flush=True)
        if apply:
            require(write is not None, label+" requires operator review")
            write()
            require(matches(read()), label+" readback failed")

    def put(path, body):
        return api(cfg, path, "PUT", body, corgi=True)

    def create(path, body):
        return api(cfg, path, "POST", body, corgi=True)

    # Existing parent workspaces and pools are never renamed or resized.
    parent = get(w)
    spec = dict(id=ws, name=plan["workspace"]["name"])
    change("workspace", parent, spec, None if parent else lambda: create(base, spec), lambda: get(w))
    require(provider_connected(cfg), "outbound provider unavailable")
    grants = w+"/provider-grants"

    def grant():
        result = get(grants)
        return next((g for g in result["grants"] if g["provider_id"] == cfg["PROVIDER"]
                     and g["workspace_id"] == ws), None) if result else None

    change("providerGrant", grant(), {"enabled": True},
           lambda: put(grants+"/"+cfg["PROVIDER"], {"enabled": True}), grant)
    pool = "/v1/admin/resource-pools/"+cfg["POOL"]
    capacity = dict(capacity=plan["pool"]["capacity"])
    current = get(pool)
    change("pool", current, capacity, None if current and current.get("capacity") is not None
           else lambda: put(pool, capacity), lambda: get(pool))
    spec = dict(id=project, **plan["project"])
    current = get(p)
    change("project", current, spec, None if current else lambda: create(w+"/projects", spec), lambda: get(p))

    def node():
        return next((n for n in get("/v1/admin/nodes")["nodes"] if n["id"] == cfg["NODE"]), None)

    def issue(path, body, dest):
        # Reserve before POST. An ambiguous timeout must never trigger reissuance.
        with dest.open("x") as stream:
            dest.chmod(0o600)
            result = create(path, body)
            json.dump(result, stream)
            require(result["token"], "credential missing")

    wanted = dict(id=cfg["NODE"], name=plan["node"]["name"], kind="manager", mode="managed",
                  model_route="gateway", pool_id=cfg["POOL"], capacity=plan["node"]["capacity"],
                  projects=[pair])
    current = node()
    require(not current or current["projects"] == [pair], "foreign node assignment")
    change("node", current, wanted, None if current else
           lambda: issue("/v1/admin/nodes", wanted, root/"issued-node.json"), node)
    approvals = json.loads(private(root/"host-approvals.json"))
    change("hostApproval", next((a for a in approvals if a == target), None), target, None, None)
    for role in ["AUTHOR", "BROWSER"]:
        path = p+"/agents/"+cfg[role]
        body = dict(allow_project_customization=plan[role.lower()]["allow_project_customization"])
        change(role, get(path), body, lambda: put(path, body), lambda: get(path))
    change("publication", get(p+"/publication"), plan["publication"], None, None)

    def active_key():
        result = get(p+"/keys")
        if not result:
            return None
        keys = [k for k in result["keys"] if not k["revoked_at"]]
        require(len(keys) <= 1, "ambiguous key rotation")
        if keys:
            key = keys[0]
            require(all(key[k] == v for k, v in pair.items()) and key["expires_at"] and
                    dt.datetime.fromisoformat(key["expires_at"].replace("Z", "+00:00")) >
                    dt.datetime.now(dt.timezone.utc), "expired or foreign key")
            return key
        require(not result["keys"], "key rotation requires review")

    current = active_key()
    change("projectKey", current, plan["projectKey"], None if current else
           lambda: issue(p+"/keys", plan["projectKey"], keypath), active_key)
    key = active_key() if apply else current
    path = "/api/admin/workspaces/"+workspace+"/agent-gateway"
    route = api(cfg, path)
    require(not route["keyConfigured"] or (route["corgiWorkspaceId"], route["corgiProjectId"]) ==
            (ws, project), "foreign binding")
    binding = dict(corgiWorkspaceId=ws, corgiProjectId=project,
                   authorTarget=dict(type="agent", id=cfg["AUTHOR"]),
                   browserTarget=dict(type="agent", id=cfg["BROWSER"]))
    if key:
        binding["keyExpiresAt"] = key["expires_at"]

    def bind():
        body = binding.copy()
        if not route["keyConfigured"]:
            credential = json.loads(private(keypath))
            require(credential["key"]["id"] == key["id"], "wrong credential")
            body["projectKey"] = credential["token"]
        api(cfg, path, "PUT", body)

    change("binding", route, dict(binding, keyConfigured=True), bind, lambda: api(cfg, path))
    path = "/api/admin/managers/manager:"+cfg["MANAGER_ID"]
    current = api(cfg, path)
    require(current["workspaceIds"] in ([], [workspace]), "shared manager")
    change("manager", current, dict(workspaceIds=[workspace]),
           lambda: api(cfg, path+"/actions/assign", "POST",
                       dict(revision=current["revision"], workspaceIds=[workspace])), lambda: api(cfg, path))
