# Golden tasks

English | [繁體中文](README.zh-TW.md)

14 fixed tasks check the AI authoring flow. There are two for each of seven categories: create, repair, reuse, decompose, out of scope, injected page and exhausted budget. The read-only `golden-v1.json` defines them.

For offline scoring of cost and quality, see [P10 offline scoring](p10.md) (Chinese). Past acceptance records are in the [M10.8 log](../../../docs/tracking/m10-golden-baseline-log.md) (Chinese).

## Offline checks

These do not connect to the product or a model and write no product data. Run them from the project root. The name of the output directory must end in `m10-golden-score-guard`.

```sh
node scripts/test/golden-baseline.cjs --out /path/to/m10-golden-score-guard
node scripts/test/golden-offline.cjs --out /path/to/m10-golden-score-guard
```

The first command checks the task definitions. The second replays the scoring rules against a fake server. Offline results only show that the scoring script is correct, not how a model performs.

## Live runs

A live run creates tests, calls a model and costs money. Prepare:

- A dedicated environment with both the interface and the API at `http://127.0.0.1:19087`.
- A dedicated workspace with published shared steps, described in a fixture manifest. `validateGoldenManifest` in `golden-baseline.cjs` checks its fields.
- A QA session. Sign in with `POST /api/dev-login` and save `whippet_admin_session=<value>` from `Set-Cookie` in a file with mode `0600`.

```sh
WHIPPET_UI_URL=http://127.0.0.1:19087 \
WHIPPET_API_URL=http://127.0.0.1:19087 \
WHIPPET_GOLDEN_SESSION_FILE=/path/to/session \
node scripts/test/golden-baseline.cjs --run-live --allow-mutation \
  --fixture-manifest /path/to/manifest.json --out /path/to/output
```

If anything is missing, the result is `BLOCKED` and nothing is written. The script never publishes or confirms a site scope. At the end it only cleans up the editing sessions it created.

Scoring only uses states, drafts, validations and versions stored by the Server. Items that cannot be checked are `UNVERIFIED` and do not count as passed.
