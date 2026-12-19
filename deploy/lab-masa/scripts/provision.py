"""Check a site-managed Corgi source and assign a dedicated Whippet Manager."""
import re
import uuid

from bundle import require
from operations import api

ALIASES = {"workspace-setup", "qa-author"}


def check_corgi(cfg, workspace, apply):
    source = str(uuid.UUID(cfg["CORGI_SOURCE_ID"]))
    report = api(cfg, "/api/admin/agent-sources/"+source+"/diagnose", "POST")
    checks = report["checks"]
    require(report["ok"] is True and report["projectId"] == cfg["CORGI_PARENT"] and
            all(row["status"] == "ok" for row in checks) and
            {row["check"] for row in checks} >= ALIASES | {"ListAgents", "JWKS"},
            "check parent, REST Discovery, aliases and JWKS")
    path = "/api/workspaces/"+workspace+"/corgi-link"

    def scoped(response):
        link = response["link"]
        require(link and link["workspaceId"] == workspace and link["sourceId"] == source and
                link["externalProjectId"] == "whippet-"+workspace and link["status"] != "archived",
                "missing, foreign or archived subproject")
        return link

    link = scoped(api(cfg, path))
    if apply:
        previous = link.get("projectId")
        link = scoped(api(cfg, path+"/reconcile", "POST", {"requestId": str(uuid.uuid4())}))
        require(not previous or link.get("projectId") == previous, "subproject changed")
    require(link.get("projectId") and link["status"] == "available" and
            {a["name"] for a in link["aliases"] if a["available"] is True} == ALIASES,
            "wait for subproject and publish both A2A aliases")
    print("parent discovery, JWKS and subproject aliases OK")


def provision(cfg, apply):
    workspace = str(uuid.UUID(cfg["WORKSPACE"]))
    manager = cfg["MANAGER_ID"]
    require(re.fullmatch("[a-z0-9-]{1,64}", manager), "manager ID")
    resource = "manager:"+manager
    path = "/api/admin/managers/"+resource
    current = api(cfg, path)
    assigned = current["workspaceIds"]
    require(current["id"] == resource and (assigned in ([], [workspace]) or
            (assigned is None and cfg.get("DEDICATED_MANAGER") == "yes")), "shared manager")
    if cfg.get("CORGI_SOURCE_ID"):
        check_corgi(cfg, workspace, apply)
    else:
        require(not cfg.get("CORGI_PARENT"), "missing Corgi source")
    if assigned != [workspace]:
        if not apply:
            print("would assign dedicated manager")
            return
        api(cfg, path+"/actions/assign", "POST",
            dict(revision=current["revision"], workspaceIds=[workspace]))
        live = api(cfg, path)
        require(live["id"] == resource and live["workspaceIds"] == [workspace], "assignment failed")
    print("manager assignment OK")
