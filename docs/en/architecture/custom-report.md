# Custom report data and execution

English | [繁體中文](../../architecture/custom-report.md)

Implements the [product specification and acceptance cases](../../requirements/custom-report/spec.md) (Chinese). See the [custom report v1 contract](../contracts/custom-report-v1.md) for the fields and API format.

| Data owner | Required information and write rules |
| --- | --- |
| Draft | Stores whether the question was asked, the QA decision and the candidate settings. Settings have a schema version, stable IDs of steps and captures, timing, screenshot area, highlight locator, assertion reference, order and text. They are validated as structured data. Unknown steps and code fragments are rejected. |
| Preview | Records the script revision, digests of the capture and display settings, evidence Run ID, preview ID and completion state. Updates require the current revision and settings to avoid concurrent overwrites. A display change creates a new preview ID. |
| Published version | The existing publishing transaction pins the adopted settings and source preview, or records that there are none. A later draft can inherit and edit the settings, and validation and adoption are bound to the new revision. |
| Run | Pins the version, effective switch and settings snapshot when created. If a manual start leaves out the switch, it depends on whether that version has settings. Other triggers are off by default. Old data without the field has no settings. If it is explicitly turned on but the version has no settings, a clear error is returned. |
| Files | Use the existing Run artifact storage and access rules. The evidence index records the Run, attempt, step, item, completion state, and file reference or reason if missing. HTML refers to authorized resources of the same Run. |

## From conversation to Worker

1. Through the shared Harness, the Agent proposes candidate settings, requests an authorized trial run and reads the preview. The Server checks the operation against the conversation intent, Workspace and revision. QA adopts and publishes in the existing authorized UI. A trial run uses the sites, roles, budget and cancel rules of formal validation. Repeating the same request is deduplicated by the existing task ID.
2. When the script is generated, the chosen actions get traceable steps and captures before and after them. If the original script has no matching step, a new revision is created and validated again. The Worker provides the capture calls. They are skipped when off, and run at the moment of the action when on. Original assertions and failures are kept.
3. The Worker finds the target with Playwright and gets the highlight box in the same coordinates as the screenshot. It draws the box on the output image and handles scrolling and the offset of element screenshots. It records the result of each item, follows the existing file size and count limits and notes the reason when over the limit. Usable evidence is saved step by step. Retries of the same Run are separated by attempt number.
4. A fixed template turns the result and evidence index into the HTML shown in the app. Text from the page, QA and the model is escaped. Displaying results needs no model call. If files are missing, it reports partial completion. If writing the whole report fails, the Run details show the error. If the Worker is interrupted, the Server settles from the saved records.
5. The Worker runner, report-artifacts and Web RunArtifacts are the integration points. The standard Playwright HTML report and the custom report use separate file types and links. An existing or unsuitable Worker must not silently accept a Run that needs captures. The capability is checked before dispatch.
