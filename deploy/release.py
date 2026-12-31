"""Manual release of prebuilt Whippet images using the standard TLS overlays."""
import argparse
import base64
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys

HERE = Path(__file__).resolve().parent
COMMON = {"WHIPPET_IMAGE_TAG", "MANAGER_TOKEN", "WHIPPET_SERVER_CA_PATH"}
PROJECT = {"server": "WHIPPET_PROJECT_NAME", "runner": "WHIPPET_RUNNER_PROJECT_NAME"}
FIELDS = {
    "server": {"POSTGRES_PASSWORD", "WHIPPET_ADMIN_TOKEN", "WHIPPET_SECRET_MASTER_KEY",
               "WHIPPET_PUBLIC_ORIGIN", "WHIPPET_SERVER_TLS_DIR", "SERVER_PORT", "WEB_PORT"},
    "runner": {"MANAGER_ID", "SERVER_URL", "WORK_DIR", "MAX_WORKERS", "DOCKER_SOCKET_PATH"},
}


def require(ok, field):
    if not ok:
        raise ValueError(field)


def read_settings(role, path):
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and not info.st_mode & 0o077, "設定檔權限")
    required = COMMON | FIELDS[role] | {PROJECT[role]}
    values = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        if not line.strip() or line.startswith("#"):
            continue
        key, _, value = line.partition("=")
        require(key in required and key not in values and value, "未知、重複或空白欄位")
        values[key] = value
    require(required == values.keys(), ", ".join(sorted(required - values.keys())))
    return values


def validate(role, v):
    def match(key, pattern):
        require(re.fullmatch(pattern, v[key]), key)

    match(PROJECT[role], r"[a-z0-9][a-z0-9_-]*")
    match("WHIPPET_IMAGE_TAG", r"[A-Za-z0-9][A-Za-z0-9_.-]{0,127}")
    require(v["WHIPPET_IMAGE_TAG"].lower() not in ("local", "latest"), "WHIPPET_IMAGE_TAG")
    match("MANAGER_TOKEN", r"[0-9a-f]{64}")
    for key in ("WHIPPET_SERVER_CA_PATH", "WHIPPET_SERVER_TLS_DIR", "WORK_DIR", "DOCKER_SOCKET_PATH"):
        if key in v:
            match(key, r"/[A-Za-z0-9_./-]+")
            require(".." not in Path(v[key]).parts and Path(v[key]).resolve() != Path("/"), key)
    require(Path(v["WHIPPET_SERVER_CA_PATH"]).is_file(), "WHIPPET_SERVER_CA_PATH")
    origin = "SERVER_URL" if role == "runner" else "WHIPPET_PUBLIC_ORIGIN"
    match(origin, r"https://[A-Za-z0-9][A-Za-z0-9.-]*(?::[1-9][0-9]{0,4})?")
    require(int(v[origin].split("//")[1].partition(":")[2] or 443) <= 65535, origin)
    if role == "runner":
        match("MANAGER_ID", r"[A-Za-z0-9][A-Za-z0-9_-]*")
        match("MAX_WORKERS", r"[1-9][0-9]?")
        require(int(v["MAX_WORKERS"]) <= 64, "MAX_WORKERS")
        work = Path(v["WORK_DIR"])
        require(work.is_dir() and os.access(work, os.W_OK | os.X_OK), "WORK_DIR")
        require(Path(v["DOCKER_SOCKET_PATH"]).is_socket(), "DOCKER_SOCKET_PATH")
        return
    for key in ("WHIPPET_ADMIN_TOKEN", "POSTGRES_PASSWORD"):
        match(key, r"[0-9a-f]{64}")
    require(len({v["MANAGER_TOKEN"], v["WHIPPET_ADMIN_TOKEN"], v["POSTGRES_PASSWORD"]}) == 3,
            "機密不得共用")
    match("WHIPPET_SECRET_MASTER_KEY", r"[A-Za-z0-9+/]{43}=")
    require(len(base64.b64decode(v["WHIPPET_SECRET_MASTER_KEY"], validate=True)) == 32,
            "WHIPPET_SECRET_MASTER_KEY")
    for key in ("WEB_PORT", "SERVER_PORT"):
        match(key, r"[1-9][0-9]{0,4}")
        require(int(v[key]) <= 65535, key)
    require(v["WEB_PORT"] != v["SERVER_PORT"], "連接埠重複")
    for name in ("server.crt", "server.key"):
        require((Path(v["WHIPPET_SERVER_TLS_DIR"]) / name).is_file(), name)
    migrations = HERE.parent / "services/server/db/migration"
    for script in ("V1__schema.sql", "V2__interactive_mcp.sql", "V3__interactive_execution.sql",
                   "V4__message_notices.sql"):
        require((migrations / script).is_file(), f"Flyway {script}")


def run(role, path, apply):
    values = read_settings(role, path)
    validate(role, values)
    # Ignore inherited Compose overrides, profiles and implicit dotenv files.
    env = {k: os.environ[k] for k in ("PATH", "HOME", "TMPDIR") if k in os.environ}
    env.update(values)
    compose = ["docker-compose"] if shutil.which("docker-compose") else ["docker", "compose"]
    overlay = "server.tls" if role == "server" else "runner.ca"
    compose += ["--env-file", os.devnull, "-p", values[PROJECT[role]],
                "-f", f"compose.{role}.yml", "-f", f"compose.{overlay}.yml"]

    def invoke(args):
        return subprocess.run(args, env=env, cwd=HERE, check=True, capture_output=True).stdout

    invoke(compose + ["config", "--quiet"])
    print(f"{role} 設定預檢通過")
    if apply:
        images = invoke(compose + ["--profile", "build", "config", "--images"]).decode().split()
        invoke(["docker", "image", "inspect", "--format", "{{.Id}}", *images])
        targets = ["server", "web"] if role == "server" else ["manager"]
        invoke(compose + ["up", "-d", "--no-build", "--pull", "never", "--wait",
                          "--wait-timeout", "180", *targets])
        print(f"{role} 已啟動，請執行業務驗收")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("role", choices=PROJECT)
    parser.add_argument("settings", type=Path)
    parser.add_argument("--apply", action="store_true", help="明確執行發布")
    args = parser.parse_args()
    try:
        run(args.role, args.settings, args.apply)
    except UnicodeError:
        sys.exit("編碼錯誤")
    except ValueError as error:
        sys.exit(f"設定錯誤：{error}")
    except OSError:
        sys.exit("請檢查設定檔、路徑及 Docker 工具")
    except subprocess.CalledProcessError as error:
        step = next(x for x in ("config", "inspect", "up") if x in error.cmd)
        sys.exit(f"{step} 失敗，請依部署指南檢查，勿公開設定與日誌")
