"""Use only on an isolated Docker engine with a locally built bundle."""
import base64
import os
import secrets
import socket
import subprocess
import sys
import tempfile
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent/"scripts"))
from bundle import sha
from database import docker, inspect, sql
from operations import execute
from argparse import Namespace


def exercise(root, folder, project):
    db = "whippet_qa"
    pwd = secrets.token_hex(20)
    pg = project+"-pg"
    docker("run", "-d", "--rm", "--name", pg, "--network", project, "--pull", "never",
           "--label", "com.docker.compose.project="+pg, "--label", "com.docker.compose.service=postgres",
           "--label", "whippet.dedicated="+db, "-e", "POSTGRES_DB="+db, "-e", "POSTGRES_PASSWORD="+pwd,
           "postgres:16.11-bookworm")
    for _ in range(45):
        try:
            docker("exec", pg, "pg_isready", "-h", "127.0.0.1", "-U", "postgres")
            break
        except subprocess.CalledProcessError:
            time.sleep(1)
    mount = inspect(pg)["Mounts"][0]["Source"]
    cert = root/"ca.pem"
    subprocess.run(["openssl", "req", "-newkey", "rsa:2048", "-nodes", "-x509", "-days", "1",
                    "-subj", "/CN=localhost", "-addext", f"subjectAltName=IP:127.0.0.1,DNS:{project}-server-1",
                    "-keyout", root/"key.pem", "-out", cert], capture_output=True, check=True)
    tls = root/"tls"
    tls.mkdir(mode=0o755)
    (tls/"server.crt").write_bytes(cert.read_bytes())
    (tls/"server.key").write_bytes((root/"key.pem").read_bytes())
    tls.chmod(0o755)
    for path in tls.iterdir():
        path.chmod(0o644)  # Synthetic cert in a private temp root.
    (root/"default.conf").write_text("""
server {
  listen 443 ssl;
  ssl_certificate /ca.pem;
  ssl_certificate_key /key.pem;
  resolver 127.0.0.11 valid=1s;
  location / {
    set $web http://PROJECT-web-1;
    proxy_pass $web;
    proxy_set_header Host $http_host;
  }
}""".replace("PROJECT", project))
    proxy = docker("run", "-d", "--rm", "--name", project+"-proxy", "--network", project,
                   "-p", "127.0.0.1::443", "--pull", "never", "-v", f"{cert}:/ca.pem:ro",
                   "-v", f"{root}/key.pem:/key.pem:ro",
                   "-v", f"{root}/default.conf:/etc/nginx/conf.d/default.conf:ro", "nginx:alpine")
    port = inspect(proxy)["NetworkSettings"]["Ports"]["443/tcp"][0]["HostPort"]
    reports = root/"artifacts"
    reports.mkdir()
    admin = secrets.token_hex(24)
    (root/"server.env").write_text(f"MANAGER_TOKEN={pwd}\nWHIPPET_ADMIN_TOKEN={admin}\n"
        "WHIPPET_SECRET_MASTER_KEY="+base64.b64encode(os.urandom(32)).decode()+"\n")
    (root/"key-recovery.md").write_text("synthetic isolated vault")
    cfg = dict(PROJECT=project, NETWORK=project, POSTGRES=pg, DB_PROJECT=pg, PG_MOUNT=mount,
               HOST=socket.gethostname(), DB=db, PASSWORD=pwd, OWNER="postgres", REPORTS=str(reports),
               ENGINE=docker("info", "--format", "{{.ID}}"), ADMIN_TOKEN=admin,
               CA=str(cert), CA_SHA256=sha(cert), ORIGIN="https://127.0.0.1:"+port)
    config = root/"lab.env"

    def write():
        config.write_text("".join(f"{k}={v}\n" for k, v in cfg.items()))

    write()
    args = Namespace(command="deploy", config=config, empty=True, bundle=folder,
                     manifest_sha256=sha(folder/"manifest.json"))
    execute(args)
    server = inspect(project+"-server-1")
    assert "SSL_CERT_FILE=/run/lab-ca.pem" in server["Config"]["Env"]
    assert any(m["Destination"] == "/run/lab-ca.pem" and not m["RW"] and
               m["Source"] == str(cert) for m in server["Mounts"])
    print("read-only Lab CA mount OK")
    sql(pg, "postgres", db, "CREATE TABLE qa_marker AS SELECT 42 AS n")
    (reports/"sample").write_text("report")
    args.empty = False
    execute(args)
    assert sql(pg, "postgres", db, "SELECT n FROM qa_marker") == "42"
    assert (reports/"sample").read_text() == "report"
    print("repeat deployment preserved marker and report")
    original = (root/"server.env").read_text()
    for token in (secrets.token_hex(24), admin):
        (root/"server.env").write_text(original.replace(admin, token))
        cfg["ADMIN_TOKEN"] = token
        write()
        execute(args)
        assert (reports/"sample").read_text() == "report"
    print("admin rotation and rollback OK")
    sql(pg, "postgres", db, "UPDATE flyway_schema_history SET checksum=123 WHERE version='1'")
    try:
        execute(args)
    except ValueError as error:
        assert "V1 mismatch" in str(error)
        print("baseline mismatch refused")
    else:
        raise AssertionError("schema mismatch accepted")
    cfg["DB"] = "whippet_wrong"
    write()
    try:
        execute(args)
    except (ValueError, subprocess.CalledProcessError):
        print("wrong DB refused")
    else:
        raise AssertionError("wrong DB")


if __name__ == "__main__":
    os.umask(0o077)
    name = "masa-qa-"+secrets.token_hex(6)
    docker("network", "create", name)
    try:
        with tempfile.TemporaryDirectory() as temp:
            exercise(Path(temp).resolve(), Path(sys.argv[1]).resolve(), name)
    except subprocess.CalledProcessError as error:
        print("isolated command failed", error.returncode, file=sys.stderr)
        sys.exit(2)
    finally:
        for item in docker("ps", "-aq", "--filter", "network="+name).splitlines():
            if inspect(item)["Name"].startswith("/"+name+"-"):
                docker("rm", "-fv", item)
        docker("network", "rm", name)
