# W1-06 demo shop baseline

English | [繁體中文](README.zh-TW.md)

Rebuilds the guest cart from [E01 and E10 to E12](../../../docs/requirements/qa-workflow/acceptance.md) (Chinese). It uses no Lab pages, accounts or past Runs. Whippet `dc85b4d` and Corgi `cad6d7e` are the reference versions. The original request, synthetic QA permissions, six expected values, page SHA-256 and integration requirements are fixed in [baseline.json](baseline.json). Create a new version for later extensions and keep v1.

## Run in isolation

In the repo root, use Node 22, the Playwright and Chromium pinned by the Worker lockfile, and the toolchains named by the two Go modules. If the Worker is already built, run these two lines.

```sh
node scripts/test/qa-workflow/run.mjs
sh scripts/test/qa-workflow/faults.sh
```

To limit where the build writes, prepare a separate Worker in this directory. The commands below are only for the first setup. Use a new directory to run again. If you already have matching dependencies, you can replace `npm ci` with a symlink to that node_modules and only read it.

```sh
cd scripts/test/qa-workflow
QA_LOCAL="${WHIPPET_QA_LOCAL:-$HOME/workspace/tests/whippet/qa-workflow}"
mkdir -p "$QA_LOCAL/worker"
cp -R ../../../runtimes/worker/{src,package.json,package-lock.json,tsconfig.json} "$QA_LOCAL/worker/"
(cd "$QA_LOCAL/worker" && npm ci && npm run build)
node run.mjs "$QA_LOCAL/worker"
```

- `node site.mjs E01` or `node site.mjs E10` starts one site, prints its random loopback origin and content digest, and stops with Ctrl-C. The code entry is `startSite(scenario, onAction?)`, which returns origin, sha256, actions and close. Reloading resets the cart, and restarting clears the counters. The browser has no admin endpoint to change prices or cut connections.
- `run.mjs` starts the site itself and gives the same [browser steps](cart.spec.ts) and fixed procedure to the manual entry of the local Worker, with only that site allowed. Each round writes to `$WHIPPET_QA_LOCAL/round-*/{E01,E10}/` (default `~/workspace/tests/whippet/qa-workflow/round-*/`, never in the repo). It keeps input.json, evidence.json, and result.json, results.json, report.html and attachments under output. It opens the report in Chromium to check the six steps, and another tab to check the reset. workerActions are the times of the two clicks seen by the site. The full record, including the reset check, is listed separately.
- E01 must be succeeded. E10 only makes the total for two cans show NT$100. The Worker must return failed, and both the error and HTML must show the expected NT$120 and the actual NT$100. Exit code 0 means both match the baseline, and the original E10 failure is kept. Any other error exits with a non-zero code.
- `faults.sh` uses a Go overlay to add the tests to their packages with `-race -count=1`. go vet cannot open files added by an overlay, so vet is off for these tests. Each round saves its environment and two test logs in `$WHIPPET_QA_LOCAL/faults-*/`. It only connects to httptest endpoints created by its own process.

| Case | Interruption and control | Evidence to check |
| --- | --- | --- |
| E11 | Manager capacity 1. The WebSocket is closed after the first ACK with startup blocked, after a synthetic action is written to file, and after a result is received but not saved | The second task is rejected before release and runs after it. After reconnecting, run, attempt and result message ID are compared. Each task runs once, with a peak of 1 |
| E12 | Refused connection before sending, response dropped after acceptance, disconnect after a successful finish that was not settled, 409 for an expired lease, cancellation by the user | The current Gateway client gets the task again with the same key and looks up the original attempt. Not settled stays running, expired and cancelled become cancelled. The log lists sending, settling and cancelling separately |

## Full integration and evidence

The commands above only verify the local Worker, the Manager with a stand-in runtime, and the Gateway client with a stand-in HTTP endpoint. Run and attempt are local IDs. There is no model, Docker, platform publishing or production counting. In E11 the test holds the second task, and in E12 the test drives the resend with the same key. Reconciliation and deduplication still have to be verified with a real queue and Corgi.

1. Freeze versions and the budget in a separate environment from the list in baseline.json. An administrator first checks the synthetic accounts, dedicated Workspace, site permissions and the digest of the content the Worker actually gets. Docker needs a separate isolated forwarder and cannot use the host loopback directly. Record missing items as BLOCKED, and do not connect to a shared Lab.
2. Open a normal QA session, submit the fixed request in the Web app and confirm the plan. For E01, record whether the summary was automatic, run the published version after a person confirms publishing, and check both reports item by item. For E10, use the original expected values, keep the failure and check that publishing is blocked. Do not add scripts by hand or write to the database.
3. Run each interruption point of E11 and E12 in a separate round, and compare the original case, tasks, release and side effects. Reconcile unknown results first, do not continue cancelled work, reject expired operations and keep the original cancellation record.

For each round, add one row with the fields below to a new directory. Give a reason for missing values. Keep only redacted results, without keys, Cookies, model input or sensitive screens. List a repeated round after a failure separately, and clean up only the resources of that round.

```text
task card,case,entry,round,Taipei time,operator,source commit,image digest,Corgi version,model,budget,data version,site digest
identity,Workspace,scope,action or fault point,expected,actual,verdict,accepted ms,total ms,decisions,result after reload,side effects
request,Test,revision,Run,attempt,task,release,reconciliation,published version,validation report,published report,evidence path,defect,retest round,cleanup
```
