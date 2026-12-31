# XA-03 native baseline and XA-06 cost comparison

English | [繁體中文](README.zh-TW.md)

Organizes existing evidence according to the [acceptance measurements](../../../docs/requirements/external-ai/acceptance.md#量測) (Chinese). It needs Python 3.9+, only reads standard input, and does not connect to a database, tenant or model. The empty table contains no measured values.

```sh
cd scripts/test/external-ai
python3 -B -m unittest -v test_cost
umask 077
work="$HOME/workspace/tests/whippet/xa-03/03b-baseline"
mkdir -p "$work"
(set -C; python3 -B cost.py --template > "$work/batch.json")
# Fill it in on your machine, then run
python3 -B cost.py < "$work/batch.json"
```

## Collect and reconcile

1. Write the test data version, module versions, initial state and acceptance conditions in one local list, and use its lowercase `shasum -a 256` digest as `fixtureHash`. Each entry point starts from the same snapshot. Fill in the first array item, `native` (native conversation), first. For XA-06, add one item each for `copilot` and `second`. Every entry point needs the same positive integer case numbers, scenarios, digest and three-letter uppercase currency. For `fixedLicense`, enter the amount for the same period, or null if unknown.
2. Fill in `attempts` one by one, keep the failures, and use the same number when repeating a case. `report` compares the result and failed stage with a known report. Enter `success: true` if they were read correctly. It does not count as publishing. `reuse` reuses everything and skips authoring, `missing_module` fills the given gap, and `failure_repair` fixes the planned failure and keeps the assertion. Enter true for these three only if the condition is met and the formal validation, summary and publishing by a person can be found, otherwise false. Remove scenarios you did not run. Do not fill in zeros.
3. Connect the entry point, dispatch, Worker, model side and bill by request ID. Enter only redacted codes. `requestId` is a local one-to-one UUID, with the mapping kept separately. Use one row per request and stage, and merge retries into it. Reusing a request across attempts or repeating a row is rejected. The stages are query, submit (plan_propose), native planning (planning), authoring, summary, repair, formal validation (validation) and publish. List only the stages that happened, and keep a row even without usage data.
4. As integers, enter the added platform model calls modelCalls, input plus output tokens, the number of Corgi subprojects corgiSubcases, tool calls toolCalls and retries. Also enter workerSeconds, latencyMs, attributable credits and incrementalCost in the same currency. Enter the cost once, as the reconciled total increment. Do not add Credits that are already included, and count a Corgi forward and the same item at the model once. A missing field or null means unknown. Enter 0 only when you confirmed no usage. Never include raw text, credentials or logs.

## Read the results

The output lists each entry point with its details (requests become serial numbers within the entry point), stage totals, and statistics for each scenario and the whole batch. Latency is the sum of the rows, and the success rate is the share of successful attempts. The cost per successful publication is the incremental cost of all attempts in the group divided by the number of distinct cases published. Fixed licenses are listed separately. With no publication or any missing usage, the unit cost is null. Decimals are printed as decimal strings. Without a bill, do not claim that it is free.

Exit code 2 means a wrong format or baseline, and 1 means that model calls for external queries or plan submission are not zero or unknown. 0 only means that the rows entered do not trigger these problems. Check missingEntries, missingScenarios, every stage and the bill before the person responsible accepts it. The tool cannot find omitted rows or check whether evidence is genuine.

Add `--require-complete` to check the table before wider use. All three entry points, four scenarios, costs, usage, and the queries and plan submissions of each external entry point must be recorded. Each entry point needs at least one published case, and every attempt that led to a publication must list formal validation, summary and publishing. If something is missing it returns 1. See missingEntries, missingScenarios and measurementGaps. A person still has to check the bill, acceptance and authorization.

## Local integration acceptance

Use an isolated full copy of the source and a disposable PostgreSQL under `~/workspace/`. Set TEST_DATABASE_URL, apply all Flyway migrations of the same version and validate them. TMPDIR, GOCACHE, GOPATH and GOMODCACHE must be absolute paths in that work area. Use the Node, Go and Python versions of the project. Full acceptance also needs the Agent Bridge built in the copy, and PLAYWRIGHT_BROWSERS_PATH with Chromium in the work area.

From the root of the copy, run `python3 -B scripts/test/external-ai/verify.py --browser`. It runs the client checks, the measurement unit tests and the Server assembly cases in order. Without --browser it only checks what needs no browser. If you already have an isolated Go runner, get the -run argument with `--browser --pattern`, pass the output of `go test -json -count=1 -tags integration` for the assembly package to `--browser --stdin`, and check the client and measurements separately. Both ends of the pipe must succeed. It is rejected if any listed case is missing, skipped or failed, or the package did not finish. It only prints assembly statistics and the names of missing tests. Look into failures in the isolated environment. Remove the dedicated data and caches at the end.

This check does not cover interaction in the Web app, real tenant sign-in, network deployment or bills. Record each of them separately according to the [acceptance table](../../../docs/requirements/external-ai/acceptance.md) (Chinese).
