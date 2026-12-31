# Managed import for external AI

English | [繁體中文](README.zh-TW.md)

Use this only in a trusted admin environment. The deployment provides the PostgreSQL `DATABASE_URL` and points
`WHIPPET_INTERACTIVE_PROFILES` to the same JSON settings file as the Server.
The environment must verify the operator and bind `--actor`. Regular users must not be able to name an administrator or get the database credentials.
Run from `services/server`. Check first, then apply the same file.

```sh
go run ./cmd/interactive-import --actor "$ADMIN_ID" < "$BATCH_FILE"
go run ./cmd/interactive-import --actor "$ADMIN_ID" --apply < "$BATCH_FILE"
```

stdin takes one UTF-8 JSON object of at most 16 KiB. Both arrays are required, and one of them may be empty.
Unknown fields, duplicate keys, and repeated settings for the same external identity or the same workspace and entry point are rejected.
With `expectedRevision` 0 an item can only be added. To update, enter the current revision in the database.
To disable an item, set `enabled: false` explicitly. Leaving out an item keeps its settings. The import creates no users, memberships or workspaces.

The example below is synthetic. Replace it with the actual issuer, tenant, stable subject (oid for Entra) and existing platform IDs.
An external identity is shared by issuer, tenant and subject, so it affects every entry point with that combination.
A policy applies to a workspace and profile ID. The example keeps the minimal XA-01 authorization. The empty `budget` object uses the default limits.

```json
{
  "identities": [{
    "issuer": "https://id.example.org", "tenant": "example", "subject": "reader",
    "userId": "qa", "enabled": true, "expectedRevision": 0
  }],
  "policies": [{
    "workspaceId": "aaaaaaaa-0000-4000-8000-000000000001", "profileId": "enterprise",
    "enabled": true, "tools": ["workspace_list"], "allowedFields": ["workspaceId", "name"],
    "budget": {}, "expectedRevision": 0
  }]
}
```

For XA-03, choose tools and fields from the [deployment field table](../../../../docs/en/deploy/interactive.md#xa-03-read-only-policy). tools must contain workspace_list and stay within the profile, and allowedFields must contain workspaceId and name. Neither accepts duplicates. To add only report summaries, add report_get to the tools of both the profile and the policy, and add runId, result, stages and errorCategory to the policy allowedFields. Send the full lists when updating.

For XA-04 drafts and plans, choose tools and fields from the [deployment notes](../../../../docs/en/deploy/interactive.md#xa-04-drafts-and-plans). First check them against the profile and registry of the same version. Add draft_create and plan_propose only for workspaces approved for writing. A policy does not grant OAuth scopes. Keep budget as an empty object.

By default it only reads, and checks the operator (site_admin or superadmin), entry point, IDs and revisions.
Applying checks again and commits the whole batch with an interactive_event audit record for each item. Each revision increases by one.
If a lost connection leaves the commit result unknown, check the revisions and audit before retrying.
Exit code 0 means success, 1 a failed database, permission or revision check, and 2 invalid arguments, settings or input.

After integration, run `go test ./cmd/interactive-import`. Also point `TEST_DATABASE_URL` to an isolated test database with the XA-01
structure and run `go test -tags integration ./cmd/interactive-import -v`.
The transaction tests use temporary tables on a single connection and are skipped without a test database.
