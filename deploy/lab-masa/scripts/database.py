import ipaddress
import json
import re
import shutil
import subprocess
import tarfile
import tempfile
import time
import uuid
import zlib
from pathlib import Path

from bundle import run, require, sha


def docker(*args, **opts):
    return run("docker", *args, **opts).decode().strip()


def inspect(name):
    return json.loads(docker("container", "inspect", name))[0]


def sql(container, owner, db, query):
    return docker("exec", "-i", container, "psql", "-XAtq", "-v", "ON_ERROR_STOP=1",
                  "-U", owner, "-d", db, data=query.encode())


def checksum(path):
    value = 0
    for line in path.read_text(encoding="utf-8-sig").splitlines():
        value = zlib.crc32(line.encode(), value)
    return str(value if value < 2**31 else value-2**32)


class Database:
    def __init__(self, cfg):
        self.cfg = cfg
        self.db = cfg["DB"]
        self.owner = cfg["OWNER"]
        self.root = Path(cfg["PRIVATE"])
        self.reports = Path(cfg["REPORTS"])
        require(self.reports.is_absolute() and self.reports.resolve() == self.reports
                and self.reports.is_dir() and self.reports.name == "artifacts", "report mount")
        require(re.fullmatch(r"whippet_[a-z0-9_]{1,48}", self.db) and
                re.fullmatch(r"[a-z][a-z0-9_]{0,48}", self.owner), "database identity")
        info = inspect(cfg["POSTGRES"])
        self.container = info["Id"]
        self.image = info["Image"]
        labels = info["Config"]["Labels"]
        require(labels.get("com.docker.compose.project") == cfg["DB_PROJECT"] and
                labels.get("com.docker.compose.service") == "postgres", "postgres labels")
        require(any(m["Destination"] == "/var/lib/postgresql/data" and
                    m["Source"] == cfg["PG_MOUNT"] for m in info["Mounts"]), "postgres mount")
        ip = info["NetworkSettings"]["Networks"][cfg["NETWORK"]]["IPAddress"]
        cfg["DB_IP"] = str(ipaddress.IPv4Address(ip))
        require(self.query("SELECT current_database(),current_user,pg_get_userbyid(datdba) "
                           "FROM pg_database WHERE datname=current_database()") ==
                "|".join([self.db, self.owner, self.owner]), "wrong database or owner")
        require(self.query("SHOW server_version_num").startswith("16"), "postgres version")
        self.empty = self.query("SELECT count(*) FROM pg_class c JOIN pg_namespace n "
                                "ON n.oid=c.relnamespace WHERE nspname !~ '^pg_' "
                                "AND nspname <> 'information_schema'") == "0"

    def query(self, query):
        return sql(self.container, self.owner, self.db, query)

    def baseline(self, files, *, complete=False):
        if self.empty and not complete:
            return
        history = json.loads(self.query("""
            SELECT coalesce(json_agg(json_build_array(version, type, script, success, checksum)
                                     ORDER BY installed_rank), '[]'::json)
            FROM public.flyway_schema_history
        """))
        require(0 < len(history) <= len(files), "unsupported schema")
        for version, (row, path) in enumerate(zip(history, files), 1):
            require(row == [str(version), "SQL", path.name, True, int(checksum(path))],
                    f"V{version} mismatch: check Flyway history")
        require(not complete or len(history) == len(files), "incomplete migration")

    def backup(self, config):
        dest = Path(tempfile.mkdtemp(prefix="backup-", dir=self.root))
        dump = dest/"database.dump"
        with dump.open("xb") as stream:
            subprocess.run(["docker", "exec", self.container, "pg_dump", "-Fc", "-U",
                            self.owner, "-d", self.db], stdout=stream, stderr=subprocess.PIPE,
                           timeout=900, check=True)
        with tarfile.open(dest/"reports.tar", "w") as archive:
            archive.add(self.reports, arcname="artifacts")
        with tarfile.open(dest/"reports.tar") as archive:
            for item in archive:
                require(item.isfile() or item.isdir(), "unexpected report link")
                if item.isfile():
                    with archive.extractfile(item) as stream:
                        while stream.read(1048576):
                            pass
        for path in [config, self.root/"server.env", self.root/"key-recovery.md"]:
            require(path.stat().st_size and not path.stat().st_mode & 0o077, "private file mode")
            shutil.copyfile(path, dest/path.name)
        if (self.root/"current.json").exists():
            shutil.copyfile(self.root/"current.json", dest/"current.json")
        self.verify_restore(dump)
        (dest/"verified.json").write_text(json.dumps({p.name: sha(p) for p in dest.iterdir()}))
        print("restore verified", dest.name, flush=True)

    def verify_restore(self, dump):
        name = "masa-restore-"+uuid.uuid4().hex
        temp = docker("run", "-d", "--rm", "--network", "none", "--pull", "never",
                      "--tmpfs", "/var/lib/postgresql/data", "-e", "POSTGRES_HOST_AUTH_METHOD=trust",
                      "-e", "POSTGRES_USER="+self.owner, "-e", "POSTGRES_DB="+self.db,
                      "--name", name, self.image)
        try:
            for _ in range(60):
                try:
                    docker("exec", temp, "pg_isready", "-h", "127.0.0.1", "-U", self.owner, "-d", self.db)
                    break
                except subprocess.CalledProcessError:
                    time.sleep(1)
            with dump.open("rb") as stream:
                subprocess.run(["docker", "exec", "-i", temp, "pg_restore", "-e", "-O", "-x",
                                "-U", self.owner, "-d", self.db], stdin=stream, capture_output=True,
                               timeout=900, check=True)
            if not self.empty:
                sql(temp, self.owner, self.db, "SELECT count(*) FROM public.runs; "
                    "SELECT count(*) FROM public.workspaces")
        finally:
            docker("stop", "-t", "5", temp)

    def reset(self, args):
        require(not self.empty and args.environment == self.cfg["PROJECT"] and
                args.database == self.db and args.confirm == "ERASE-"+self.db, "reset confirmation")
        require(self.cfg["DEDICATED"] == "yes" and
                inspect(self.container)["Config"]["Labels"].get("whippet.dedicated") == self.db,
                "shared instance")
        self.check_idle()
        self.backup(args.config)
        self.check_idle()
        sql(self.container, self.owner, "postgres", f'DROP DATABASE "{self.db}"')

    def check_idle(self):
        uuid.UUID(self.cfg["WORKSPACE"])
        require(self.query(f"""
            SELECT NOT EXISTS(SELECT FROM pg_database WHERE NOT datistemplate
                              AND datname NOT IN ('postgres',current_database()))
              AND NOT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database()
                             AND pid<>pg_backend_pid())
              AND NOT EXISTS(SELECT FROM public.workspaces WHERE id<>'{self.cfg["WORKSPACE"]}')
              AND NOT EXISTS(SELECT FROM public.runs WHERE NOT slot_released OR status NOT IN
                  ('succeeded','failed','cancelled','timed_out','interrupted'))
              AND NOT EXISTS(SELECT FROM public.agent_browser_leases WHERE state<>'closed')
              AND NOT EXISTS(SELECT FROM public.dispatch_attempts WHERE state<>'closed')
              AND NOT EXISTS(SELECT FROM public.external_author_claims WHERE state='active')
        """) == "t", "shared, active or foreign data")
