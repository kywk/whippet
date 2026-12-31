# CR1 custom report contract

English | [繁體中文](../../../contracts/custom-report-v1.md)

## Published runs

`POST /api/tests/{id}/runs` accepts an empty body or a JSON object and uses the existing permission to run tests in the Workspace.

| Field | Behavior |
| --- | --- |
| `versionId` | Optional. A published version of the same Test, or the current published version if left out. Returns `404` if the version does not belong to that Test. |
| `customReport` | Optional boolean. If left out, it depends on whether the chosen version has custom report settings. `false` turns off capture for this run. `true` for a version without settings returns `409 custom_report_not_configured`. |

When the Server creates a Run, it pins the version and a snapshot of the custom report. When the CR1 integration tests create a published version of a single Test, they put the object shown below for dispatch in the `test_versions.custom_report` JSONB column. Without custom report settings, published Runs have it off. Other triggers such as validation, inspection and re-tests are off by default.

Version details and lists return `hasCustomReport`. Run details and the Run history of a test return `customReportEnabled`, so the choice of every manual run is visible. If the HTML is saved, `customReportUrl` is also returned. Runs with capture on also have `customReportStatus`.

| Status | Condition |
| --- | --- |
| `pending` | The Run is still in progress and the report is not complete. |
| `ready` | The HTML, full index and all PNG files listed in the index are saved for the same attempt. |
| `partial` | The Run has ended and part of the report can be read. The HTML, index or PNG files may be missing, or the index records unfinished items. |
| `unavailable` | The Run has ended without saving the HTML or index. |

The `status` and existing `reportUrl` of a Run provide the test result and the standard Playwright report.

## Dispatch to the Manager and Worker

If `hello.payload.customReportSchemaVersion` of the Manager is `1`, the current Worker image supports this contract. The image declares it with `org.whippet.worker.custom-report=1`. If it is missing or another version, the Server cannot dispatch custom report Runs, but normal Runs still work. A Run with capture on waits for a managed node with this capability, and the capability of the connection is checked again when a dispatch is repeated.

If `payload.customReport` is missing in the dispatch, it is off. When on, it contains the pinned settings object and the `versionId` of the run. The Worker receives the same object in `/work/input.json` and identifies its context by `runId`, `attemptId`, `testId` and `versionId`.

```json
{
  "schemaVersion": 1,
  "items": [
    {
      "id": "total-after-submit",
      "stepId": "submit-order",
      "timing": "after",
      "title": "Total after placing the order",
      "description": "Highlight the amount due for this order.",
      "capture": "element",
      "target": "[data-testid=order-summary]",
      "highlight": "[data-testid=order-total]"
    },
    {
      "id": "submit-summary",
      "stepId": "submit-order",
      "timing": "before",
      "title": "Check before submitting"
    }
  ]
}
```

- `items` is an array of at most 64 items, in the order of the report. `id` is unique in the settings, and `stepId` matches a capture point in the script. Both accept 1 to 128 characters of `[A-Za-z0-9_.:-]`.
- `timing` is `before` or `after`. `title` is required, with at most 256 UTF-16 units. The optional `description` has at most 2048 UTF-16 units.
- `capture` is optional, `page` or `element`. `element` needs `target`. `target` and `highlight` are Playwright locator strings of at most 1024 UTF-16 units each. Without `capture`, only the summary is recorded, and both locator fields are left out too.

## Files and authorization

| Worker output and upload name | `kind` in the list | Read format and size |
| --- | --- | --- |
| `custom-report.html` | `custom-report` | `text/html; charset=utf-8`, at most 64 MiB. |
| `custom-report.json` | `custom-report-index` | `application/json`, at most 1 MiB. |
| `data/<40 lowercase hexadecimal characters>.png` | As for normal screenshots | `image/png`, sharing the individual and total limits of normal screenshots. |

The index has `schemaVersion: 1`, `status: "complete" | "partial"` and `items`. Each item has its capture ID, step and timing, and a `status` of `complete`, `partial`, `missing` or `not_run`. Items with a saved screenshot have a relative `artifact` path, and missing ones a `reason`. The index can contain the `runId`, `attemptId`, `testId`, `versionId` and `testStatus` of the run. If `runId` or `attemptId` is present in the upload, it must match the given run. The Run status decides whether it succeeded.

The Manager uses `POST /api/manager/runs/{id}/artifacts/{name}` with the node authorization and `X-Attempt-Id`. Upload the available PNG files first, then the HTML and index. A wrong name, wrong index content or capture turned off returns `400`, too large `413`, and a wrong or ended attempt or conflicting content under the same name `409`. If uploading the custom report fails, the test result is still sent.

`GET /api/runs/{id}/artifacts` lists the files of the current attempt, and each file needs the same Workspace permission. The HTML uses the security sandbox and existing file links limited to the Run, and can read PNG files of the same Run with relative `data/…` paths. The page is static HTML with inline styles.

## CR2 editing conversation and preview

The REST paths below start with `/api/tests/{testId}/editing-sessions/{sessionId}/custom-report` and need a platform identity of QA with permission to test in the Workspace. All IDs in responses are UUIDs.

| Method and relative path | Request body | Response |
| --- | --- | --- |
| GET prefix | Empty | `200`, custom report state of the current draft. |
| POST `/decision` | `{revision,stateRevision,action,requestId?}` | `200`, full updated state. |
| PUT prefix | `{revision,stateRevision,settings}` | `200`, saves the candidate settings and returns the full state. |
| POST `/previews` | `{revision,stateRevision,requestId,sourcePreviewId?}` | `202`, preview object. |
| GET `/previews/{previewId}` | Empty | `200`, preview object with the current evidence state. |

The state is `{draftRevision,stateRevision,validationReady,behaviorConfirmed,decision,candidate?,latestPreviewId?,previewRequestId?}`. `stateRevision` starts at 0 and increases when settings, decisions or previews are written. `decision` is `undecided`, `configure` or `skip`. `candidate` has the same shape as the v1 dispatch settings. `latestPreviewId` is the most recent preview of this draft. After changing the settings, it can be the source for rendering again. After a script revision or a new binding of the normal validation, the state goes back to waiting for the current validation and confirmation of the behavior by QA.

- `confirm_behavior` confirms the latest formal validation that passed and can be read. After confirming, QA can choose `configure` to start the settings, or `skip` to remember skipping. `discard` drops the custom report and is remembered as skipped. After skipping, QA can still choose to configure it.
- `authorize_preview` accepts a `requestId` given by QA. The one-time permission to try the same candidate settings goes into the next author snapshot. A change of settings or a finished trial run clears it. QA can also start a trial run directly with `POST /previews`.
- Every `stepId` in `settings.items` must match a `await reportStep(page, "literal-id", …)` capture point in the draft. An empty array is for a summary preview.

A preview returns `{id,draftRevision,evidenceRunId,settings,status,runStatus,reportUrl?,indexUrl?,sourcePreviewId?,createdAt}`. `status` is `pending`, `ready`, `partial` or `unavailable` as above, and can be read together with `runStatus`, the test result of the same run. A new trial run uses the script, sites, roles, time limit and cancellation of formal validation, and keeps the existing validation evidence and publishing binding. The dispatch keeps `kind:"run"`. A draft preview adds a top-level `revision` and leaves out `versionId`, and the Worker index and HTML show that draft revision. A preview only runs Playwright. A managed Manager that supports custom reports takes it from the local queue, in every Workspace and without Corgi.

To render again, provide the `sourcePreviewId` of the same draft. If the finished evidence Run has an index and the item IDs, steps, timing, screenshot areas, targets and highlight settings are the same, its index and PNG files are reused to create a new preview with the current titles, notes and order. `steps[].assertion.expected` and `actual` of the index still come from the same run. Missing files are shown in the preview. After changing the capture settings, start a new trial run.

In the same editing session, the same `requestId` and parameters return the same `id` and `evidenceRunId`. The same ID with other parameters, an old revision or state version, missing confirmation of the behavior by QA, or the wrong endpoint for rendering again returns `409 conflict`. An invalid field or unknown step returns `400 invalid_request`. A request across Workspaces or with an ID of another Session returns `404 not_found`, and an Agent Bearer on the QA REST returns `403 forbidden`.

The Run history comes from `GET /api/tests/{testId}/runs?view=summary&scope=editing&editingSessionId={sessionId}`, where custom previews are listed as draft validations. `scope=formal` reads runs of published versions. The paged history and `GET /api/tests/{testId}/versions?view=summary` return `{items,nextAfter}`, or `{items}` without `view`. The file list is `{items:[{name,kind?,size,contentType,url}]}`.

### CR2 shared Harness

The tools of Registry 17.1 run through the existing Manager HTTPS callback or MCP `task_tool_call`. MCP interaction gets a task from `author_start`, and MCP tasks from `task_claim`. Builtin, Vercel and pi use the same managed Harness. Tool receipts use the Run, attempt and call ID of their entry. A preview they create can also be checked with the REST above and the same `evidenceRunId`.

To enter the custom report of a single Test with `author_start`, the draft must be written by AI and the site scope of the Workspace confirmed. Use an Agent Token of the same Workspace and the current editing session, draft revision and contextRevision. `author_start` uses the external author for this interaction, and the Workspace can keep its existing author engine.

| Tool | Parameters | Result |
| --- | --- | --- |
| `propose_custom_report` | `{stateRevision,settings}` | Full state |
| `request_custom_report_preview` | `{stateRevision,requestId}` | Preview object |
| `read_custom_report_preview` | `{previewId}` | Preview object |

`customReport` in AuthorInput has the same shape as the QA state object. The Server checks the current Workspace, editing session and version, and the tools allowed by the snapshot. A trial run also needs the frozen QA permission and candidate settings that are still valid. The reference guide is `whippet://skill/test-author/references/custom-report`.

## CR3 adoption, publishing and inheritance

With a platform session, QA calls `POST /adopt` under the prefix above with `{revision,stateRevision,previewId,requestId}`. On success it returns `200` and the full state with `adoptedPreviewId`. In one transaction, the Server checks the QA identity, current draft, current candidate settings, latest preview, passed formal validation, passed test of the evidence Run and complete required captures. An outdated preview returns `409 custom_report_preview_stale`, and an unfinished test or capture `409 custom_report_preview_incomplete`. Repeating the original request with the same Session, QA and `requestId` returns the original receipt, even after publishing. The same ID with other parameters returns `409 conflict`.

The existing `POST /api/tests/{testId}/publish` pins the adopted settings and source preview in the new version. `customReportPreviewId` in the version details identifies the source. A new editing session inherits the settings of its source version. After normal validation passes and QA confirms, choosing `configure` loads them as candidate settings. A new draft has its own validation, preview and adoption record. After `skip` or `discard`, a normal version can be published as before.
