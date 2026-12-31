# User guide

English | [繁體中文](../../guides/usage.md)

This guide takes you through the main flow, from signing in to running a published test. Start once Whippet is [deployed](../../../deploy/README.md). See the [glossary](../GLOSSARY.md) for terms.

## Sign in and interface

1. Open Whippet, choose a development identity and sign in. The preselected **QA User** can create and run tests. To manage members or agent sources, choose an identity with that permission. See [roles and permissions](../SPEC.md#3-roles-and-permissions).
2. If the deployment has an admin key, the sign-in page asks for it.
3. Language and light or dark theme are under "Display" at the top right of the sign-in page, and under "More" in the sidebar after you sign in.

## Run an existing test

1. Choose the workspace and test in the sidebar.
2. Select "Run published version". While it runs you can watch it live or cancel it. Closing the page does not affect the run.
3. When it finishes, open the report to see the result, errors, screenshots and the Playwright report.

Published tests do not need AI. They still run when the model or Corgi is offline.

## Set up a workspace

A workspace admin does this once.

1. In "Workspace settings", describe the testing goal and sites in the conversation. AI can explore only after you confirm the site scope.
2. For each site, choose whether to test the guest flow, the signed-in flow or both.
3. For sites that need sign-in, enter test accounts in the dedicated fields and verify the sign-in. Do not write credentials in the conversation.
4. Check the proposal and select "Confirm and apply proposal".

Writing tests in a conversation needs AI. A site administrator first creates an [agent source](../architecture/agent-gateway.md), then assigns it to the workspace. You can use a [direct model](../../../services/server/README.md#diagnose-and-switch-direct-models), an [external agent](../skills/whippet-worker/references/setup.md) or [Corgi](corgi-operations-runbook.md).

## Create a test

1. Select "Add test" and describe the actions and expected results. For example, "Add a sparkling drink to the cart and check that the quantity and total change together."
2. If a similar case appears, choose to edit the existing script or continue with a new one.
3. Check the steps and expected results that AI lists, then select "Start building the test".
4. AI writes and validates the draft. Work continues after you close the page, and you see the latest progress when you return.
5. After validation passes, view the report and select "Publish".
6. Publishing does not start a run. Select "Run published version" when you need one.

If validation fails, read the report first. When the test is wrong, ask AI to fix it. When the site is wrong, keep the failed result. The system never relaxes expectations to get a pass.

## Change a test

Select "Edit test" and describe what to change. The system creates a draft from the published version, which stays in use until you publish a new one. If you do not need the change, select "Discard draft".

To write the script yourself, use "Edit script manually". Manual scripts have the same site limits and also need to pass validation before publishing.

## More features

| Feature | Description |
| --- | --- |
| Shared steps | Turn common steps such as sign-in into reusable versions. See the [product specification](../SPEC.md#4-domain-model) |
| Custom reports | Choose the steps, screenshots and notes to show. See [custom reports](../architecture/custom-report.md) |
| Live view | Watch the browser during a run. See [live view](live-view.md) |
| Work from AI tools | Use the workspace browser or claim work over MCP. See the [MCP guide](mcp-agent.md) |

## Troubleshooting

| Situation | What to do |
| --- | --- |
| No answer after sending a message | Reload first and check whether it was accepted, then decide whether to send it again |
| A test stays in the queue | Ask an administrator to check that a runner is online and has capacity. See the [Manager guide](../../../services/manager/README.md) |
| Authoring cannot start | Check that the workspace has an available agent source and a confirmed site scope |
| Publishing is not possible | A changed draft must be validated again, and the report and version notes must be ready |
| No live view | Switch to JPEG, or check the network as described in [live view](live-view.md) |
