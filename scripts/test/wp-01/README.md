# WP-01 offline replay

English | [繁體中文](README.zh-TW.md)

Run from the Whippet root on one clean version. You need macOS, Python 3.10+, Go 1.27.5, Node 22.19+ and Docker, with the Go modules, the packages of the Worker lockfile in ~/.npm, postgres:16-alpine and flyway/flyway:13.15.0 prepared in advance. Use the local Docker and never a shared database. Running again overwrites evidence with the same names, so first confirm that it can be replaced.

```bash
set -eu
umask 077
export TMPDIR="$HOME/workspace/tests/whippet/ai-perf-w0"
mkdir -p "$TMPDIR"
test "$(realpath "$TMPDIR")" = "$TMPDIR"
wp=scripts/test/wp-01
python3 -B "$wp/test_report.py"
python3 -B "$wp/replay.py" > "$TMPDIR/r07.txt"
bash "$wp/worker.sh" > "$TMPDIR/worker.txt"
python3 -B "$wp/report.py" > "$TMPDIR/summary.json"
```

- The seed uses the synthetic title check of RF-07. Each group has one warm-up batch, then three rounds of four parallel batches. Each batch has its own database and keeps the original sequential Tick. Area A has ten tasks. The first send triggers a cancellation in area B, which also has an expiry query and an interrupted recovery. instant, slow (3 seconds each), 429, silent (300 ms) and dual (competing Ticks) are imported separately. dual is not a verification of HA takeover. Pooling is not enabled.
- The existing drive replaces the original Tick and has no enqueue time. Observation and the number of batches are only changed in a temporary Go overlay, which stops if its anchors drift. The raw WP rows are nanoseconds since the call to CreateAuthor for its return, the first send, the return of the stand-in and reading the state after the second Tick, with a success flag. CONTROL rows contain the nanoseconds of two Ticks, cancel, query and recovery, and the counts of resends, failures and timeouts. Times come from the monotonic clock of one machine.
- queueMs runs from the return of CreateAuthor to the send, including the remaining creations of the same batch. readUpperMs includes other tasks and a two-second wait. elapsedMs is an upper bound until the test reads back. 429 and silent count as a send error and a timeout, which says nothing about the final task state. Each area B has 12 tasks. Raw values are kept and no P95 is estimated. A percentile is item ceil(pN) in ascending order.
- The Worker uses the synthetic builtin task of managed-route.test, starts the real author/main.js each time and gets fixed offline replies on standard input. firstRequestMs runs from before the process is created until the first model request. elapsedMs runs until the process ends. firstPass is only the share that produced the expected message with a single request. Each segment is counted in serialized UTF-8 bytes, not tokens.
- The frontend part takes readPlan and poll from ConversationPlan, with the real planControls, an instant API stand-in and virtual timers. The first five minutes are draft and the next five running, without a validationRunId. Only getPlan of this component is counted, with the first load subtracted, and without events or reconnects. It does not apply to any backend task or the whole site.
- summary.json keeps the segments and the list of unknowns. The six JSONL files only export G00 v1. The first two digits of trace number the five groups above and the Worker from 01, and the last six are the number within the group. The full critical path was not observed, so spans is null and the stand-in time is not subtracted. The three paths are independent, and click-to-paint, model usage, real quality and Manager cold start were not measured. This does not show that P01 or an SLA passed.
