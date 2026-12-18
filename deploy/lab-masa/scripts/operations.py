import fcntl
import http.client
import json
import os
import re
import socket
import ssl
from pathlib import Path
from urllib.parse import urlsplit

from bundle import load, require, sha
from database import Database, docker, inspect

HERE = Path(__file__).resolve().parents[1]


def private(path):
    require(path.is_file() and not path.is_symlink() and not path.stat().st_mode & 0o077,
            "expected private file")
    return path.read_text()


def origin(value):
    url = urlsplit(value)
    require(url.scheme == "https" and url.hostname and not url.username and
            value == "https://"+url.netloc, "expected HTTPS origin")
    return url.netloc


def api(cfg, path, method="GET", body=None, corgi=False, missing=False):
    key = "CORGI" if corgi else "ORIGIN"
    tls = ssl.create_default_context(cafile=cfg["CA"])
    conn = http.client.HTTPSConnection(origin(cfg[key]), context=tls, timeout=6)
    headers = ({"Authorization": "Bearer "+cfg["CORGI_TOKEN"]} if corgi else
               {"X-Whippet-Admin-Token": cfg["ADMIN_TOKEN"]})
    try:
        conn.request(method, path, None if body is None else json.dumps(body),
                     {**headers, "Content-Type": "application/json"})
        response = conn.getresponse()
        raw = response.read(4194304)
        if missing and response.status == 404:
            return None
        require(200 <= response.status < 300, "HTTPS status "+str(response.status))
        return json.loads(raw) if raw else {}
    finally:
        conn.close()


def services(cfg):
    project = cfg["PROJECT"]
    ids = docker("ps", "-aq", "--filter", "label=com.docker.compose.project="+project)
    found = {}
    for ident in ids.splitlines():
        info = inspect(ident)
        role = info["Config"]["Labels"]["com.docker.compose.service"]
        require(role in ("server", "web", "migrate") and role not in found and
                info["Name"] == f"/{project}-{role}-1", "unexpected project service")
        if role == "server":
            require(any(m["Source"] == cfg["REPORTS"] and m["Destination"] == "/data/artifacts"
                        for m in info["Mounts"]), "wrong server mount")
            require(any(e.startswith("DATABASE_URL=") and
                        urlsplit(e[13:]).path == "/"+cfg["DB"] and
                        urlsplit(e[13:]).hostname == cfg["DB_IP"] for e in info["Config"]["Env"]),
                    "server database mismatch")
        found[role] = info
    return found


def deploy(cfg, db, args, old):
    require(db.empty == args.empty and (not db.empty or not old), "empty target requires explicit new stack")
    require(re.fullmatch("[a-zA-Z0-9_-]{12,}", cfg["PASSWORD"]), "DB password format")
    require(sha(args.bundle/"manifest.json") == args.manifest_sha256, "untrusted manifest")
    require(not db.empty or not any(db.reports.iterdir()), "new stack needs empty reports")
    db.baseline(args.bundle)
    images = load(args.bundle, "lab", args.manifest_sha256)
    db.backup(args.config)
    state = db.root/"current.json"
    previous = {role: obj["Image"] for role, obj in old.items()}
    (db.root/"previous.json").write_text(json.dumps(previous))
    compose_keys = ("PROJECT", "PRIVATE", "DB", "DB_IP", "OWNER", "PASSWORD", "ORIGIN",
                    "REPORTS", "NETWORK", "CA")
    env = {**os.environ, **{k: cfg[k] for k in compose_keys}, **images,
           "SQL_DIR": str(args.bundle.resolve()/"sql")}

    def compose(*cmd):
        docker("compose", "--env-file", "/dev/null", "-p", cfg["PROJECT"], "-f", HERE/"compose.yml",
               *cmd, env=env, timeout=300)

    compose("config", "-q")
    compose("run", "--rm", "--no-deps", "migrate")
    db.empty = False
    db.baseline(args.bundle)
    try:
        compose("up", "-d", "--wait", "--wait-timeout", "120", "server", "web")
        live = services(cfg)
        for role in ["server", "web"]:
            require(live[role]["Image"] == images[role.upper()+"_IMAGE"], "unexpected live image")
        require(api(cfg, "/api/me"), "HTTPS readiness")
    except Exception:
        compose("stop", "web", "server")
        raise
    tmp = state.with_suffix(".tmp")
    tmp.write_text(json.dumps(dict(images=images, manifest=args.manifest_sha256)))
    tmp.replace(state)
    print("Flyway, readiness and HTTPS OK")


def provider_connected(cfg):
    return any(p["id"] == cfg["PROVIDER"] and p["enabled"] and p["available"]
               and p["connection_mode"] == "outbound" and p["connection_state"] == "connected"
               for p in api(cfg, "/v1/admin/providers", corgi=True)["providers"])


def runner(cfg, args):
    manager = cfg["MANAGER_ID"]
    require(re.fullmatch("[a-z0-9-]{1,64}", manager), "manager ID")
    work = Path(cfg["JOURNAL"])
    sock = Path(cfg["SOCKET"])
    require(work.is_absolute() and work.is_dir() and work.resolve() == work and
            not work.stat().st_mode & 0o077 and sock.is_socket(), "runner mounts")
    tokens = Path(cfg["PRIVATE"])/"runner.env"
    values = dict(line.split("=", 1) for line in private(tokens).splitlines() if line)
    require(values.keys() == {"MANAGER_TOKEN", "WHIPPET_AUTHOR_INTENT_API_KEY",
                              "WHIPPET_AUTHOR_INTENT_BASE_URL", "WHIPPET_AUTHOR_INTENT_MODEL"}
            and all(values.values()), "runner credentials")
    origin(urlsplit(values["WHIPPET_AUTHOR_INTENT_BASE_URL"])._replace(path="").geturl())
    require(cfg["RESOURCE"] == "manager:"+manager, "manager resource")
    node = api(cfg, "/api/admin/managers/"+cfg["RESOURCE"])
    require(node["id"] == cfg["RESOURCE"] and node["id"].split(":", 1)[-1] == manager and
            node["connection"] in ("offline", "waiting_connection"), "duplicate or wrong manager")
    require(provider_connected(cfg), "outbound provider")
    images = load(args.bundle, "runner", args.manifest_sha256)
    require(images["WORKER_IMAGE"] == cfg["WORKER_DIGEST"], "worker version")
    name = "masa-manager-"+manager
    require(not docker("ps", "-q", "--filter", "label=whippet.manager="+manager), "duplicate manager")
    docker("run", "-d", "--rm", "--init", "--pull", "never", "--name", name,
           "--label", "whippet.manager="+manager, "--env-file", tokens,
           "-e", "SERVER_URL="+cfg["ORIGIN"], "-e", "MANAGER_ID="+manager,
           "-e", "WHIPPET_MANAGED_AUTHOR=true", "-e", "WHIPPET_MANAGED_BROWSER=true", "-e", "WORKER_IMAGE="+images["WORKER_IMAGE"],
           "-e", "WORK_DIR="+str(work), "-e", "SERVER_CA_FILE=/ca.pem",
           "-e", "WHIPPET_AUTHOR_INTENT_CA_FILE=/ca.pem", "-v", cfg["CA"]+":/ca.pem:ro",
           "-v", f"{work}:{work}", "-v", f"{sock}:/var/run/docker.sock", images["MANAGER_IMAGE"])
    print("manager started")


def execute(args):
    args.config = args.config.absolute()
    root = args.config.parent
    require(not root.stat().st_mode & 0o077, "private directory required")
    cfg = dict(line.split("=", 1) for line in private(args.config).splitlines()
               if line and not line.startswith("#"))
    cfg["PRIVATE"] = str(root)
    require(cfg["HOST"] == socket.gethostname() and re.fullmatch("masa-[a-z0-9-]+", cfg["PROJECT"]),
            "wrong host or project")
    origin(cfg["ORIGIN"])
    require(Path(cfg["CA"]).is_absolute() and sha(Path(cfg["CA"])) == cfg["CA_SHA256"], "CA mismatch")
    if args.command in ("doctor", "smoke", "provision"):
        from checks import doctor, smoke
        from provision import provision
    if args.command == "doctor":
        return doctor(cfg, args.json)
    if args.command == "provision" and not args.apply:
        return provision(cfg, False)
    with (root/".lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if args.command == "provision":
            return provision(cfg, True)
        if args.command == "smoke":
            return smoke(cfg, args)
        require(docker("info", "--format", "{{.ID}}") == cfg["ENGINE"], "wrong Docker engine")
        if args.command == "start-runner":
            return runner(cfg, args)
        db = Database(cfg)
        old = services(cfg)
        if args.command == "deploy":
            return deploy(cfg, db, args, old)
        if args.command == "backup":
            return db.backup(args.config)
        require(args.command == "reset" and not any(i["State"]["Running"] for i in old.values()),
                "stop services first")
        db.reset(args)
