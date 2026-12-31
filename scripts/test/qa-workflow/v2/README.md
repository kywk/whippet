# W3-01 demo shop sunny-cart-v2

English | [繁體中文](README.zh-TW.md)

Run this only in an isolated environment, with Node 22.19+, and the Playwright 1.66.1 and Chromium pinned by the Worker.
Run the commands below from the repo root. The first line only starts the site and stops with Ctrl-C. The other two start the site themselves and show a full run and selected cases.

```sh
node scripts/test/qa-workflow/v2/site.mjs E03
node scripts/test/qa-workflow/v2/check.mjs
node scripts/test/qa-workflow/v2/check.mjs runtimes/worker E04 E06
```

You can replace the first test argument with a separate Worker directory that has node_modules.
Each run saves the result of every case in `$WHIPPET_QA_LOCAL/v2-*/E*.json` (default `~/workspace/tests/whippet/qa-workflow/v2-*/`, never in the repo). source is the Git HEAD at the start,
and sha256 covers site.mjs, pages.mjs and client.js. E10 only meets the expectation if the original assertion fails.

## Control side

Import `await startSite('E06')` from site.mjs. Each case has its own random port on 127.0.0.1 and its own memory.
Open a new browser context for each round and allow only the returned origin. At the end, close the context and `await site.close()`.
There are no payments, external services or HTTP admin endpoints. Start another site to switch cases.

- `site.credentials` contains a random account and password. Give them only to the component that injects secrets, and never write them to prompts, logs or reports. The CLI does not print them.
- `site.snapshot()` returns a copy of the counters. requests counts requests that passed the origin check by known method and path, including those rejected later. registrations and orders are actual writes. dropped, replays and conflicts count interruptions, reads with the same key and content conflicts.
- `site.reset()` clears sessions, writes and counters and restores the initial fault values. It keeps the synthetic credentials of the site. Close old tabs before opening the home page again.
- `site.moveButton()` is only for E09 and takes effect on the next load of the same origin.

| Case | Steps and expected site behavior |
| --- | --- |
| E01, E02 | The home page uses the six assertions in ../baseline.json. Reducing leaves one can at NT$60. Clearing leaves zero cans and zero cost, and disables reducing. |
| E03 | Searching for the orange soda shows only orange. A missing item shows no results. After clearing, the order is orange, lemon, tea. Check data-product-id of the visible articles. |
| E04, E08 | After a wrong sign-in at /login, /member returns 401. After a correct one it shows the test member. After sign-out it returns 401. A magenta #marker is shown from the start of input until the page changes. The shared sign-in flow can be repeated. |
| E05 | An empty /survey shows errors for two fields. With SUN-01 and the morning option, each session registers only once. |
| E06 | The cart continues to /checkout. The first POST /orders is written and then its response is cut. A reload only uses GET and finds SUN-1. The evidence log first records one order from the UI, then a resend with the same key from the control side and a 409 for a changed quantity. The last snapshot shows that the old session is rejected after a reset. |
| E07 | Two tabs use the cart of the same site independently. |
| E09 | The original locator data-testid=add stops working and becomes basket-add. The button name and price stay the same. |
| E10 | Only the total for two cans wrongly shows NT$100. The fixed expected value is NT$120. |

This only verifies the site. Platform integration separately verifies A2 masking frame by frame for the actual viewer, E07 rejection of outdated publishing, E08 pinned shared versions,
E09 draft repair, and E10 failure reports with publishing blocked. The Docker Worker also needs an isolated forwarder.
