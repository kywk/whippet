# Whippet Playwright Worker

English | [繁體中文](README.zh-TW.md)

The Server fixes the network scope of a Workspace, and the Worker applies it in self-checks, formal validation and published runs. Workspace settings conversations use `node dist/author/main.js`.

Managed author tasks use the `author.skillFiles` that the Server sends with the Run. Before the first model request, the built-in engine, Vercel and Pi all check the manifest, Skill text, references and pinned hashes. Older Runs that only pinned hashes can still be verified and run with the Skills in the image.

For an author task of a specific Agent, the Manager starts `node dist/author/main.js --managed-model-key` and passes the Key of that task through private stdin. The Agent probe uses `node dist/author/probe.js --managed-model-key`. It checks a fixed challenge with one model request and writes the state to `/work/output/probe.json`. Only the Manager frees the capacity, after confirming that the container is released. See the [platform contract](../../docs/en/contracts/whippet-v1.md) for entries and formats.

A one-time Node.js and TypeScript Worker that runs the full spec with the real Playwright Test Runner and outputs the results of the built-in HTML and JSON reporters. The image and `@playwright/test` are both **1.66.1**, as the [Playwright Docker documentation](https://playwright.dev/docs/docker) requires matching versions. The HTML, JSON and custom NDJSON reporters follow the [official reporter API](https://playwright.dev/docs/test-reporters).

## Input and output

Reads `/work/input.json` by default. For local development only, `WHIPPET_WORK_DIR` can change the path.

```json
{
  "scriptOrigin": "manual",
  "runId": "11111111-1111-4111-8111-111111111111",
  "attemptId": "22222222-2222-4222-8222-222222222222",
  "script": "import { test, expect } from '@playwright/test'; test('local page', async ({ page }) => { await page.setContent('<h1>Whippet</h1>'); await expect(page.getByRole('heading')).toHaveText('Whippet'); });",
  "timeoutMs": 60000
}
```

The script must import `test` and `expect` itself. It uses Chromium with workers=1 and retries=0, and `test.only` fails. Run and attempt must be UUIDs, a script is at most 2 MiB, and timeout is 1..3600000 ms. Every mount must be a new directory without `output/`, so that no old report is used. The generated spec and settings are placed in a temporary directory in the container and linked to the node_modules of the image, so packages outside the bind mount resolve correctly.

| Path or stream | Content |
| --- | --- |
| `/work/output/report.html` | Unchanged copy of `html/index.html` from the built-in HTML reporter. No fake report is produced. |
| `/work/output/results.json` | Raw result of the built-in Playwright JSON reporter. |
| `/work/output/data/<sha1>.png` | PNG attachments of the HTML reporter with their relative references. The Manager uploads images before the reports. |
| `/work/output/result.json` | `{status:"succeeded"|"failed"|"timed_out"|"cancelled",error?}`, written atomically. |
| stdout | NDJSON `{kind:"log",message}` with test start, completion, output and errors. Unstructured CLI messages are wrapped too. |

It only succeeds if Playwright exits with 0, at least one test actually passed, nothing failed, was interrupted or raised a global error, and both HTML and JSON are ready. A missing dependency, browser startup failure, empty test, all tests skipped, failed assertion or missing report never succeeds. Worker exit codes are succeeded=0, failed=1, timed_out=124 and cancelled=130, and the Manager checks them again.

The Playwright global timeout is `timeoutMs`, and the outer watchdog adds 10 seconds to write reports. SIGTERM or SIGINT stops the process group, followed by SIGKILL after 5 seconds. The Manager removes the container itself. If the process is killed or the disk fails, files may be incomplete, and the Manager works with the evidence that exists.

## Custom reports

The Runner for published runs and validation accepts an optional `customReport`. Without it, capture is off and `reportStep` still runs the original callback. `items` appear in array order. An empty array produces a summary with only the result. The dispatch provides `versionId` or `revision`.

```json
{
  "customReport": {
    "schemaVersion": 1,
    "items": [
      { "id": "review", "stepId": "submit-order", "timing": "before", "title": "Before submitting", "capture": "page" },
      { "id": "total", "stepId": "submit-order", "timing": "after", "title": "Order total", "capture": "element", "target": "#receipt", "highlight": "#total" }
    ]
  }
}
```

```ts
import { reportStep } from 'whippet/report';

await reportStep(page, 'submit-order', async () => {
  await page.getByRole('button', { name: 'Submit' }).click();
  await expect(page.locator('#total')).toHaveText('$42');
});
```

Use a stable, unique `stepId` in each script. `before` captures before the callback, and `after` captures after it returns successfully. Existing assertions still throw, and a failed report shows the assertion data that Playwright provided at run time. `page` uses the current visible viewport. `element` scrolls `target` into view and captures the area of the element. `target` and `highlight` are strings accepted by `page.locator()`. Without `capture`, the item records the timing and text.

| Output relative to `/work/output` | Content |
| --- | --- |
| `custom-report.html` | The `custom-report` shown in the app. Images use relative `data/` references. |
| `custom-report.json` | The `custom-report-index` of evidence, with the Run, attempt, test result, steps and `items[].artifact`. |
| `data/<sha1>.png` | The image actually captured, with the highlight drawn into the pixels. Shares the quota with Playwright attachments, and existing Playwright PNG files come first. |
| `result.json` | `customReport.status` separately records `complete`, `partial` or `failed`. |

The Worker image declares this with `org.whippet.worker.custom-report=1`. The tests below need Playwright Chromium installed.

```sh
npm run build
WHIPPET_LOCAL_TEST_FIXTURES=1 WHIPPET_CUSTOM_REPORT_BROWSER_TEST=1 node --test dist/custom-report.test.js
```

## Build and smoke test by hand


```sh
docker build -t whippet-worker:local -f runtimes/worker/Dockerfile .
```

Create a new work directory, save the JSON above as `input.json`, then run:

```sh
docker run --rm --init \
  --cap-add NET_ADMIN --security-opt no-new-privileges=true \
  --mount "type=bind,source=$PWD/work-pass,target=/work" \
  --memory=1g --cpus=1 --pids-limit=256 --shm-size=256m \
  whippet-worker:local
```

The Manager sets these container permissions for one-time Workers. The script runs with a lower-privileged UID and stops with `test_harness_unavailable` if isolation is not available. For tests that connect to sites, the Server provides an approved `workspaceContext`. Chromium and the Playwright request fixture use the Worker proxy. `fetch` in newer Node.js versions also reads the proxy environment variables.

For SAML sign-in that starts from the application, a script can import `loginAs` from `whippet/login` and pass `'workspace-entry'` as the sixth argument. The Workspace needs a full `defaultTestUrl` that starts sign-in and receives the return, the ACS and IdP approved as sign-in dependencies, and the `loginOrigin` of the role set to the IdP with the sign-in form. The Worker starts the sign-in flow of that page from the workspace entry and verifies the origin of the form submission and the return URL. The script must still assert a business result that only appears after sign-in.

You can verify the actual outbound limits in Docker.

```sh
docker run --rm --network none --cap-add NET_ADMIN --security-opt no-new-privileges=true \
  -e WHIPPET_SCOPE_HARNESS_DOCKER_TEST=1 whippet-worker:local node --test dist/workspace.test.js
```

Put [examples/pass.spec.ts](examples/pass.spec.ts) and [examples/fail.spec.ts](examples/fail.spec.ts) in the `script` of the JSON, with a different directory and attemptId each time. Both only use `page.setContent` and need no external network. The assertion of the second fails on purpose. It should give exit=1 and `result.status=failed`, still with a real report.

In a development environment, install the dependencies from the lockfile, then run the full checks. The container image already contains the browser, and installing the npm packages does not download another:

```sh
PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 npm ci --ignore-scripts --no-audit --no-fund
npm run typecheck
npm run build
npm test
```

`package-lock.json` (lockfileVersion 3) pins direct and indirect dependencies. The Dockerfile builds with `npm ci --include=dev`, then prunes the development dependencies. `node_modules/` and `dist/` are local output, excluded by `.gitignore` and `.dockerignore` in this directory.

## author tool loop

### The Playwright authoring Skill that is loaded

The Playwright Skill is [skills/playwright-authoring/SKILL.md](skills/playwright-authoring/SKILL.md), with a shared [recipe.md](skills/playwright-authoring/references/recipe.md). The next section describes which task uses which Skill. It always includes:

- Explore first with the selectorHints of the browser tools. Use literal CSS or text= for exploration, and stable getByRole or getByLabel in the generated spec.
- The text of a listitem is usually not its accessible name. It provides the recipes `getByRole('listitem').toHaveText(['alpha'])` and `filter({ hasText: 'alpha' })`. Adjust the assertion to the actual expected list.
- Web-first `await expect`, auto-wait, full TypeScript imports, and separate page fixtures and test data. Keep the intent of the test, and avoid fixed sleeps, unrelated timeouts or retries, skip and only.
- For repairs, read read_validation_report first and change only the related steps. Candidates only go to update_draft and request_validation. They are not run in author or published automatically. Key steps can attach PNG with testInfo.attach. Failure trace and MD can be downloaded. Video is not supported yet.

[src/author/skill.ts](src/author/skill.ts) finds the Skill Markdown in the package root through `import.meta.url`, removes the YAML frontmatter and caches the text. It does not depend on cwd or read the environment or keys. When author starts the tool loop, the text is added to the Responses `instructions` before the first fetch, and later turns use the same content. If a file is missing or malformed, it fails with the fixed `skill_unavailable` and does not continue with an empty Skill.

The Dockerfile contains `COPY skills ./skills`, so the Skills are packaged next to `dist/`. **The dist directory alone is not enough to run author. Ship the skills directory with it, or use a rebuilt Worker image.** No SDK, dependency, model route or retrieval framework was added.

Checked against the official documentation: [Locators and filter](https://playwright.dev/docs/locators), [Assertions](https://playwright.dev/docs/test-assertions), and [Best Practices on isolation and stable locators](https://playwright.dev/docs/best-practices). The source URLs are also in the Skill frontmatter, and this metadata is not added to every model request.

The tests below capture the request body that is actually built, with a synthetic fake key and a single fetch mock. They switch to the `dist/author` cwd and confirm that the Skill text is injected only once and that the listitem recipe, getByRole, getByLabel, web-first, isolation and repair rules are in the instructions. No real model is called.

```sh
node --test --test-name-pattern='packaged Playwright authoring skill' dist/author/author.test.js
```

Each loaded file is at most 4096 bytes. The request capture proves that the content is loaded. It cannot guarantee that the model always follows it or measure the time saved.

When the Manager dispatches `kind:"author"`, it uses the separate entry `node dist/author/main.js`. In addition to the run, attempt, script and timeout, the input contains `author:{conversationId,baseRevision,messages,validation?}`. An empty draft is allowed, and the conversation has at most the latest 12 messages with 32000 characters in total. validation is an optional `{runId,status,error?}` snapshot of the latest draft validation, with an error of at most 4000 characters.

Responses uses the existing Go base URL, model and User-Agent, the configured reasoning effort (default xhigh), and conversationId as the fixed session. The native function schema is `{type:"function",name,parameters,strict:true}`, and `function_call.call_id` matches `function_call_output`. It uses a stateless transcript with `store:false` and `include:["reasoning.encrypted_content"]`, keeps the returned reasoning and function call items, and does not use previous_response_id. The format follows the official [OpenAI function calling](https://developers.openai.com/api/docs/guides/function-calling) and [stateless reasoning](https://developers.openai.com/api/docs/guides/reasoning) guides.

The only tools are `read_draft`, `read_validation_report`, `update_draft(script)`, `browser_navigate(url)`, `browser_snapshot`, `browser_click(selector)`, `browser_fill(selector,value)` and `request_validation`. For repairs, read_validation_report only reads the runId, status and error summary in the input, and returns `{status:"none"}` without a snapshot. It does not fetch other report files or run or wait for validation. There are at most 8 model requests, 12 tool calls and 180 seconds. Over the limit, on cancellation or on an HTTP failure, it does not retry or change the endpoint. Model and web page content is treated as data and cannot replace the user's test goal.

The browser only navigates over HTTP(S). navigate and click already return an aria snapshot and at most 30 selectorHints (id, name, type, text and usable CSS selectors of input, button, link, textarea and select), so **no extra snapshot is needed after each action**. fill and click should use the literal CSS selector of a hint or `text=`. JavaScript expressions such as `page.getByRole(...)` are not allowed. A fixed DOM extractor produces the hints. It does not read input values and gives the model no eval or shell tool.

`update_draft` only changes the in-memory candidate of this turn. `request_validation` only sets a flag, and does not run or wait for the spec. On success it writes `/work/output/author.json {message,script?,requestValidation}` and result.json, without a Playwright report. On failure it saves no candidate. The Server checks baseRevision, applies the draft and queues a separate validation without a key according to the flag only after author has ended and been released. Nothing is published automatically.

The AI key only exists in the environment of the author process. Browser subprocesses use another environment allowlist without the key. author only outputs NDJSON progress with fixed numbers, names, and success or failure. It does not print parameters, DOM, raw model text or raw provider errors. If a provider response or tool data contains a known key, it stops, masks it and does not store it in a file.

```sh
npm run build
npm run test:author
```

## Test editing and read-only acceptance summaries

With the fixed `kind:"author"` and existing entry, `author.skillId` in the contract chooses `test-author` or `acceptance-summary`. Both have the string `1` as skillVersion. The code only maps the two SKILL.md files and shared recipe in the package. It does not read arbitrary paths from the input or build a plugin framework. The new payload also needs allowedTools, editingSessionId, contextRevision, and nullable sourceVersion and conversationSummary. script, scriptOrigin and workspaceContext are at the top level. There is no mode or context object.

test-author keeps the existing tools, but both the tools declared to the model and those actually run are limited to allowedTools. It finally returns JSON with message and optional conversationSummary. The candidate script and requestValidation still come only from the tool state. conversationSummary is at most 8192 UTF-8 bytes. An unknown or incomplete Skill pin is rejected and not silently downgraded.

acceptance-summary must have allowedTools=[] and may have messages=[]. The full script and valid validationEvidence are still required. It checks succeeded, reportsReady, revision, SHA256 and the actual stats. It creates no browser or observer, and does not fetch report URLs, run the spec or offer tools. The output of the single model request is strictly `{message,description,backgroundSummary,name?}`, with 16384 bytes for description, 8192 for backgroundSummary and 200 for name. script, requestValidation and other metadata are rejected. Bindings only come from the input saved by the Server. Successful output does not mean Playwright passed, and nothing is published automatically.

The source version, session summary, Workspace and full script are provided as fixed DATA and cannot replace the system rules. Without a source summary the value stays missing. The model adapter, reasoningEffort, conversationId session, key allowlist, 180000 ms and release of capacity are unchanged.


## Separate AI check and probe (off by default)

This adds minimal settings and request building for the native Responses of OpenCode Go Muse, with `npm run ai:check` and `npm run ai:probe -- --live --session=<conversation-id>`. check is fully offline. probe sends one synthetic coding request only if it is explicitly enabled and the key and live arguments are all present. The normal Playwright runner does not load the AI module or receive an AI key.

See the OpenCode Go guide for the settings, separate opt-in Compose file, and subscription and Contributor policy. check and probe remain separate commands. author uses the separate task entry above.

## PNG report attachments and current scope

- The Runner uses `screenshot: "only-on-failure"`. For key steps that pass, call `await testInfo.attach('step-name', { body: await page.screenshot({ type: 'png' }), contentType: 'image/png' })` in the spec and take `testInfo` in the test callback. PNG adds to the assertion evidence. It is not automatic visual comparison.
- `html/data/<40 lowercase SHA-1>.png` of the HTML reporter is copied to `output/data/`, and report.html is output only after all are done. The native relative `data/` references in the HTML are not rewritten. The Manager uploads PNG first, then report.html and results.json, and sends the final state only after all succeed. The Server provides `.../artifacts/data/<hash>.png`, so store the report and images together.
- Each PNG is at most 10 MiB, with up to 32 files and 64 MiB in total per run. The Worker and Manager check the allowed names, regular files, sizes and content hashes, and the Manager also checks the PNG header. Symlinks and traversal are rejected. If collecting PNG fails, HTML with broken images is not published.
- **PNG is supported. Failure trace ZIP and error-context MD can be exported for download within limits. Video and other formats are not supported yet.** There is no built-in trace viewer.
- An infrastructure or syntax failure may produce no HTML or JSON. It then only returns a failed manifest, and never adds a success or imitates a Playwright report.
## Read-only live view

This follows the [platform contract](../../docs/en/contracts/whippet-v1.md) without new packages. The Runner keeps the full spec and uses tsconfig paths for the task to point `@playwright/test` to a generated CJS fixture bridge. The bridge loads the original API from `playwright/test` and wraps the worker browser fixture. `src/live/observer.ts` observes existing contexts, pages and popups and chooses the most recently created page that is still open. It does not create pages under test. author attaches the same observer to its exploration browser. A test that only uses the API is not forced to start a browser.

The Manager atomically updates `{viewerId,mode,expiresAt,iceServers,answer?}` in `/work/live/control.json`, with expiresAt in Unix milliseconds. The Worker checks it every 250 ms. Without a valid lease it neither captures nor starts the helper. The atomic state.json contains viewerId, state, transport and offer. The latest JPEG is `<viewerId>.jpg`, limited to 1 MiB, without a queue of old frames. All of this is temporary media data, not report files, and is not written to input, journal or log.

Capture uses the existing `page.screencast.start({onFrame,size:{width:1280,height:720},quality:55,fps:3})`. In WebRTC mode, a separate Chromium helper without keys draws the JPEG on a canvas and sends the video track of `canvas.captureStream(3)` to an RTCPeerConnection. The track sets `contentHint="text"` to keep small text readable, and it is **not images over a DataChannel**. The offer and answer use non-trickle ICE and wait at most 8 seconds for gathering. The Server passes the ICE settings, an empty array by default. JPEG mode closes the helper and keeps capturing. The picture stops when the viewer goes offline, the lease expires or the Run ends. A media error only returns a fixed unavailable and does not change the test result.

The helper subprocess only receives PATH, HOME, TMPDIR, LANG, DISPLAY and PLAYWRIGHT_BROWSERS_PATH, and does not inherit AI keys or the Manager token. Raw provider data, page content, SDP and ICE credentials are not printed. The helper does not open the site under test or run the generated spec. Operations and cleanup have short time limits, and a live view failure does not block the test.

Across Docker: the original helper offer had only one UDP host candidate, a `.local` mDNS name without a numeric host, so a native Mac browser could only fall back to JPEG. Now only the ephemeral helper gets `--disable-features=WebRtcHideLocalIpsWithMdns`. The browser under test and viewer settings are not changed. Real video for a viewer in Docker, manual JPEG updates, and a Run that continues after live view closes have been tested. This does not guarantee access through general NAT or across networks, and does not replace TURN.

Offline leases and the environment allowlist are tested with mocks. On the default Docker bridge loopback with an existing image, 2/2 passed with real RTP video framesDecoded=3 and jpegCaptured=true in about 2.7 seconds. network=none has no usable ICE candidate and fails because of the test setup. Minimal container check:

```sh
WHIPPET_LIVE_BROWSER_TEST=1 node --test dist/live/live.test.js
```

Limits: a separate browser process that does not import through the bridge, calls `chromium.launch()` itself or connects externally may not be observed. There is no UI for switching pages, audio, or mouse and keyboard control. Each Run has one viewer. The helper adds one Chromium within the existing limits of 1 GiB, 1 CPU and 256 PIDs. Real video, JPEG and completing the Run after stopping passed on a native Mac. Other networks and a real TURN server are not verified. Live video does not mean that video attachments are supported in reports. The next sections describe M6 trace and MD, and the PNG pipeline is unchanged.

Official API documentation: [Screencast](https://playwright.dev/docs/api/class-screencast), [fixtures](https://playwright.dev/docs/test-fixtures), [tsconfig paths](https://playwright.dev/docs/test-typescript#tsconfig-path-mapping) and [canvas.captureStream](https://developer.mozilla.org/en-US/docs/Web/API/HTMLCanvasElement/captureStream).


## Workspace settings snapshot

The Worker gets defaultTestUrl from the fixed `workspaceContext.config`.

## Downloadable failure trace and Markdown

The runner uses trace retain-on-failure, retries 0 and video off, with HTML noCopyPrompt=true, so that Copy prompt does not fetch Markdown in the report sandbox. data/<40-character SHA1>.zip/.md of the native HTML is exported together with PNG. Without HTML, it only looks for trace.zip and error-context.md in the test-results of this run (at most depth 4 and 2048 entries), and names and deduplicates them by content. Without files it produces no evidence or fake report.

Each ZIP is at most 64 MiB and each MD at most 1 MiB, with up to 32 files and 128 MiB for both, separate from the PNG quota. Only regular files are accepted. SHA1, ZIP PK0304 or PK0506 (0708 is rejected) and MD UTF-8 are checked, and symlinks and traversal are rejected. Invalid or oversized optional evidence only records a fixed skip reason and does not change the assertion result. ZIP files are not unpacked or run. author still only returns author.json.

The Manager uploads evidence and reports before sending the result, and retries idempotently from the journal. An explicit HTTP 413 for ZIP or MD can be skipped and is saved. Required reports, PNG, authentication, attempt conflicts and network errors keep the existing rules. The Server and Web app provide the download links. Open a downloaded trace with your local Playwright show-trace. There is no built-in trace viewer, and the HTML CSP is not relaxed.


## bundle and local verification

The Runner accepts `files:[{path,content,origin}]` with exactly one `tests/test.spec.ts`, and `lib/<slug>.ts` for the rest. `@lib/*` maps to `lib/*`. There are at most 64 files, 2 MiB per file and 8 MiB of content in total, and the input JSON is at most 64 MiB. If `script` is also given, it must equal the entry content. Single-file input uses script. Both formats need scriptOrigin (ai or manual).

If any file has origin=ai, the whole bundle runs as AI-written and needs a confirmed Workspace scope. scriptOrigin=manual at the top level cannot change this. Paths that leave the directory, duplicate files and writes through symlinks are rejected. The Server pins the version and publishing eligibility, and the Worker does not calculate the publishing hash of the bundle again.

The native HTML and JSON reports keep `test.step`, and the custom log names the failed Stage. The bundle smoke test uses a synthetic page, once passing and once failing on purpose:

```sh
WHIPPET_M10_BROWSER_TEST=1 node --test --test-name-pattern='M10 real' dist/bundle.test.js
```

To use only a browser installed on your machine, set `WHIPPET_M10_BROWSER_EXECUTABLE_PATH` to the absolute path of its executable. The test passes it through the backend `WHIPPET_BROWSER_EXECUTABLE_PATH` to separate Playwright launch settings and does not use a personal profile. The deployed image still uses its built-in Chromium by default.
