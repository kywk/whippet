# M10 synthetic shop

English | [繁體中文](README.zh-TW.md)

For isolated acceptance only. It uses built-in Node modules and has no external dependencies, CDN, payments or real accounts.
The coordinator generates `FIXTURE_USERNAME` and `FIXTURE_PASSWORD` in memory and injects the same pair through the regular Whippet role credentials API. Never write them into a prompt, Module, evidence or this directory. `PORT` defaults to 8080.

`GET /login` → `POST /login` with the right credentials → HttpOnly session → protected `/products?q=Whippet` → `POST /orders` → `/orders/<new UUID>`. A successful sign-in must assert `account-state` on the protected page. Submitting the form is not enough. Order lookup is bound to the signed-in account. Every order gets a new ID, and later steps use that ID to check the product, quantity, total and status. Reading an old order instead is not allowed.

Deploy with an existing Node image pinned by ID and mount this script read-only. No packages are downloaded. Start it only in the M10.9 network, and confirm the scope only after the Runtime shows that the Worker can reach the origin. A `.invalid` DOM fixture or a result without a role does not count as a successful sign-in in this flow.

All data is in process memory and disappears on restart. This is an isolated HTTP test site and its cookie is not Secure. Do not expose it or use it with real data. It keeps no access log of requests, bodies or cookies. Acceptance evidence keeps only status codes, synthetic product and order IDs, and assertion results.

For sign-in acceptance per site, you can run two separate origins. To check isolation between accounts with the same role, provide a second synthetic account through the environment variables `FIXTURE_SECOND_USERNAME` and `FIXTURE_SECOND_PASSWORD`. When the second account signs in and looks up an order of the first, it gets 404.
