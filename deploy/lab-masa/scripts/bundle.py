import hashlib
import json
import re
import shutil
import subprocess
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
PARTS = dict(server="services/server", web="apps/web", manager="services/manager",
             worker="runtimes/worker")
SQL = "V1__schema.sql"
FLYWAY = "flyway/flyway:13.13.0"


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def run(*args, data=None, timeout=120, env=None):
    return subprocess.run(args, input=data, capture_output=True, check=True,
                          timeout=timeout, env=env).stdout


def sha(path):
    with path.open("rb") as stream:
        digest = hashlib.sha256()
        for block in iter(lambda: stream.read(1048576), b""):
            digest.update(block)
        return digest.hexdigest()


def freeze(dest, ref, working):
    def git(*args):
        return run("git", "-C", ROOT, *args)

    commit = git("rev-parse", "--verify", "--end-of-options", ref+"^{commit}").decode().strip()
    roots = [*PARTS.values(), "contracts/tools/registry.json", "contracts/tools/interactive-v1.json"]
    listing = (git("ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", *roots)
               if working else git("ls-tree", "-rz", "--name-only", commit, "--", *roots))
    digest = hashlib.sha256()
    for name in sorted(set(listing.decode().split("\0")) - {""}):
        path = Path(name)
        if any(p.startswith(".") or p in {"dist", "out", "coverage", "node_modules", "build",
                                           "playwright-report", "test-results"} for p in path.parts):
            continue
        if path.name != "Dockerfile" and path.suffix.lower() not in {
            ".go", ".mod", ".sum", ".sql", ".js", ".ts", ".tsx", ".css", ".json", ".html",
            ".webp", ".svg", ".png", ".ico", ".woff2", ".template", ".md", ".mjs", ".cjs", ".yaml", ".yml"
        } and not name.startswith("apps/web/vendor/agent-gateway-ui-"):
            continue
        if re.search(r"(?i)(credentials|secrets?|private)[.-].*json$|\.env\.", name):
            continue
        src = ROOT / path
        if working:
            require(not src.is_symlink() and src.resolve().is_relative_to(ROOT), "unsafe source")
            if not src.is_file():
                continue
            content = src.read_bytes()
        else:
            content = git("show", commit+":"+name)
        target = dest / path
        target.parent.mkdir(exist_ok=True, parents=True)
        target.write_bytes(content)
        # The temporary root stays private. COPY must preserve access for the
        # unprivileged Playwright process and the Nginx worker inside images.
        target.chmod(0o644)
        for parent in target.parents:
            if parent == dest:
                break
            parent.chmod(0o755)
        digest.update(name.encode()+b"\0"+hashlib.sha256(content).digest())
    return commit, digest.hexdigest()


def inspect_image(tag):
    raw = json.loads(run("docker", "image", "inspect", tag))[0]
    return raw["Id"], raw["Os"]+"/"+raw["Architecture"]


def build(args):
    out = args.bundle
    out.mkdir(mode=0o700, parents=True)
    with tempfile.TemporaryDirectory() as tmp:
        src = Path(tmp)
        commit, snapshot = freeze(src, args.commit or "HEAD", args.worktree)
        (out/"sql").mkdir()
        shutil.copyfile(src/"services/server/db/migration"/SQL, out/"sql"/SQL)
        info = dict(commit=commit, snapshot=snapshot, platform=args.platform,
                    mode="worktree" if args.worktree else "commit", sql=sha(out/"sql"/SQL), images={})
        for part, folder in PARTS.items():
            tag = f"whippet-masa-{part}:v2-{snapshot[:20]}-{args.platform.split('/')[-1]}"
            print("building", part, flush=True)
            run("docker", "build", "--platform", args.platform, "-t", tag,
                "-f", src/folder/"Dockerfile", src/folder if part == "web" else src, timeout=1800)
            image, platform = inspect_image(tag)
            require(platform == args.platform, "platform mismatch")
            info["images"][part] = dict(tag=tag, digest=image)
        require(inspect_image(FLYWAY)[1] == args.platform, "prepare matching Flyway image")
        info["images"]["flyway"] = dict(tag=FLYWAY, digest=inspect_image(FLYWAY)[0])
        for group, names in [("lab", ["server", "web", "flyway"]), ("runner", ["manager", "worker"])]:
            archive = out/(group+".tar")
            run("docker", "save", "-o", archive, *(info["images"][n]["tag"] for n in names), timeout=900)
            info[group] = sha(archive)
        (out/"manifest.json").write_text(json.dumps(info, indent=2)+"\n")
        print(json.dumps(info))


def load(folder, group, expected):
    manifest = folder/"manifest.json"
    require(sha(manifest) == expected, "untrusted manifest")
    info = json.loads(manifest.read_text())
    archive = folder/(group+".tar")
    require(sha(archive) == info[group] and sha(folder/"sql"/SQL) == info["sql"], "bundle damaged")
    run("docker", "load", "-i", archive, timeout=900)
    images = {}
    for key in (["server", "web", "flyway"] if group == "lab" else ["manager", "worker"]):
        entry = info["images"][key]
        require(inspect_image(entry["tag"]) == (entry["digest"], info["platform"]), "wrong image")
        images[key.upper()+"_IMAGE"] = entry["digest"]
    return images
