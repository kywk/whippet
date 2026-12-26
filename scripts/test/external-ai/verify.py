"""Run local XA acceptance against an isolated, prepared workspace copy."""

import argparse
import json
import os
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[3]
ASSEMBLY = "github.com/whippet/whippet/services/server/internal/server/assembly"
CORE = (
    "TestStartupSchemaVersion",
    "TestXA01A0A1HTTP", "TestXA01A0A1Postgres", "TestXA02DelegatedClientsPostgres",
    "TestXA01OIDCRequiresDelegatedUser", "TestXA01RejectsWrongSignatureAndIDToken",
    "TestXA03A3Postgres", "TestXA04A4Postgres", "TestXA07ExecutionPostgres",
    "TestM10PostgresPlanConfirmCancelAndLateResult",
    "TestM10PostgresPlanFailureAndClosedCapabilities",
    "TestM10PostgresPlanModuleDispatchIsolation", "TestPlanAutoSummary",
    "TestM109StageRetryAtomicAndIdempotent", "TestPlanRecoveryAdvancesOnePageAtATime",
    "TestStageSplitPostgresPreservesPrefixAndResumes",
    "TestM11InteractiveMCPAuthorAndWaitingPlan",
    "TestHumanPublishAfterAcceptedDelegatedEvidence",
    "TestHumanPublishRefusedWithoutAcceptedEvidence",
    "TestM11MCPRegistryReadScopeAndRevocation",
    "TestM11ExternalAuthorClaimAndImmutableSnapshot",
    "TestPostgresManagedDirectAuthorWithoutCorgi",
    "TestCorgiRouteIsAcceptedAndQueuedForTheDispatcher",
    "TestCorgiPauseAfterLastRefreshBlocksSend",
)
BROWSER = (
    "TestCrossStackRealChromiumEvidenceIsAcceptedWithoutASecondTest",
    "TestCrossStackFailedRunIsKeptAndNeverPublishes",
)


def results(lines, required):
    # Never echo test output, identifiers, request bodies or fixture data.
    passed = set()
    skipped = failed = 0
    package_ok = False
    for line in lines:
        event = json.loads(line)
        if event.get("Package") != ASSEMBLY:
            continue
        action, test = event.get("Action"), event.get("Test")
        if action == "skip":
            skipped += 1
        elif action == "fail":
            failed += 1
        elif action == "pass":
            if not test:
                package_ok = True
            elif "/" not in test:
                passed.add(test)
    missing = [name for name in required if name not in passed]
    print(json.dumps(dict(scope="local", assembly=package_ok, passed=len(passed),
                          skipped=skipped, failed=failed, missing=missing)))
    return package_ok and not (skipped or failed or missing)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--browser", action="store_true", help="require built Agent Bridge and Chromium")
    source = parser.add_mutually_exclusive_group()
    source.add_argument("--pattern", action="store_true", help="print the Go -run expression only")
    source.add_argument("--stdin", action="store_true", help="check a go test -json stream only")
    args = parser.parse_args()
    required = CORE + (BROWSER if args.browser else ())
    pattern = "^(TestXA|(" + "|".join(t for t in required if not t.startswith("TestXA")) + ")$)"
    if args.pattern:
        print(pattern)
        return 0
    if args.stdin:
        return int(not results(sys.stdin, required))

    workspace = (Path.home() / "workspace").resolve()
    if workspace not in ROOT.parents or not os.environ.get("TEST_DATABASE_URL"):
        parser.error("use an isolated ~/workspace checkout and set TEST_DATABASE_URL")
    paths = ["TMPDIR", "GOCACHE", "GOMODCACHE", "GOPATH"]
    if args.browser:
        paths.append("PLAYWRIGHT_BROWSERS_PATH")
    for name in paths:
        path = Path(os.environ.get(name, ""))
        if not path.is_absolute() or workspace not in path.resolve().parents:
            parser.error(f"set {name} under ~/workspace")
    env = dict(os.environ, GOTELEMETRY="off", GOTMPDIR=os.environ["TMPDIR"],
               NODE_DISABLE_COMPILE_CACHE="1")
    db = env.pop("TEST_DATABASE_URL")
    subprocess.run(["node", "--test", "integrations/clients.test.mjs"], cwd=ROOT, env=env, check=True)
    subprocess.run([sys.executable, "-B", "-m", "unittest", "test_cost"],
                   cwd=Path(__file__).parent, env=env, check=True)
    cmd = ["go", "test", "-json", "-count=1", "-tags", "integration",
           "./internal/server/assembly", "-run", pattern]
    with subprocess.Popen(cmd, cwd=ROOT/"services/server", env=dict(env, TEST_DATABASE_URL=db),
                          stdout=subprocess.PIPE) as proc:
        ok = results(proc.stdout, required)
        return int(proc.wait() != 0 or not ok)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (OSError, subprocess.CalledProcessError, ValueError, AttributeError):
        sys.exit("XA local verification failed. Check the test environment and JSON stream.")
