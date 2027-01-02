# Integration contracts

What the Go server promises to `ts-x-ui`'s default adapters. `api/openapi.yaml`
is generated from the server and is authoritative for shapes; this page says
what is stable and why. Everything is below `/api/v1`.

## Conventions

| Topic | Contract |
| ----- | -------- |
| Errors | RFC 9457 `application/problem+json` from go-x `apperr`: `status`, `code`, `title`, `detail`, `errors: [{field, message}]`; request ID in `X-Request-ID`; `Retry-After` on 429 |
| Sessions | HttpOnly cookie from go-x `auth/webapi`; unsafe requests need `X-CSRF-Token`, whose value `GET /auth/me` returns |
| Tokens | `Authorization: Bearer …`, same permissions model |
| Permissions | `object:action`; `*` matches anything |
| Lists | complete: `{items: []}`; paged: `{items: [], next_cursor?}` with `limit` and `cursor` |
| Versions | `ETag` on resources that can be edited, `If-Match` on `PUT`; 412 when someone else was faster |
| Secrets | never returned. `has_<secret>` says one is stored; leaving the field out keeps it; `clear_<secret>: true` removes it |
| Live changes | SSE `GET /changes` (go-x `changefeed`): `position`, `change {seq,type,id,action,scope?}` (`scope`: the owner's user ID when something only the owner may see was deleted), `gap`, `end` |

## Endpoints

| Endpoint | Module | Notes |
| -------- | ------ | ----- |
| `/auth/*` | core | go-x `auth/webapi`: `me`, `login`, `login/2fa`, `logout`, `logout/others`, `reauth`, `password`, `2fa/*`, `sessions`, `tokens`, `identities`, `sso/*` |
| `GET /setup` `POST /setup` | core | public. `{required}`; `{token, username, display_name, password}` creates the first administrator with the one-time token from the server log and answers 201 with the account, without signing in; 403 for a wrong token, 429 after too many, 404 once an account exists |
| `GET /features` | core | signed in. `{name, version, timezone, features: {<module>: bool}}`; `name` and `timezone` come from the general settings, an empty `timezone` means the browser's |
| `GET /access` | core | signed in. `{roles: [{id,label,description,permissions}], permissions: [{id,label}]}`, weakest role first |
| `GET/PUT /preferences` | core | the caller's own interface preferences: `{value: object}`, at most 64 KiB |
| `GET /version`, `GET /health` | core | go-x `buildinfo`, `health` |
| `GET/PUT /settings/{section}` | core | versioned; sections `general`, `retention`, `files`, `spaceman`, `assistant`, `slack`, `telegram`, `discord`, and `mcp`, `pulse`, `webhooks` while their module is on |
| `/users`, `/users/{id}`, `/users/{id}/reset-two-factor` | users | versioned |
| `GET /audit-events`, `POST /audit-events/verify` | audit | filters `action, actor_id, target_kind, target_id, outcome, since, until` |
| `GET /jobs`, `POST /jobs/{name}/run` | jobs | `{name, description, interval_seconds, running, last_run_at, last_duration_ms, last_error, next_run_at, runs, failures}`; run answers 202 at once, 409 while the job is running |
| `POST /files`, `GET /files/limits` | files | one file as `multipart/form-data` in the field `file`; its `id` goes into `file_ids` of a message or a task. Needs `assistant:use` or `tasks:propose` |
| `GET /storage`, `POST /storage/{category}/cleanup` | storage | `{database: {size_bytes, wal_bytes}, disk: {total_bytes, free_bytes}, categories: [{id,label,description,count,bytes,oldest_at,cleanable}], checked_at}`; cleanup takes `{older_than_days, dry_run}`, both required, and answers `{count, bytes, dry_run}` |
| `GET /mcp-tools`, `GET /mcp-activity`, `POST /mcp` (at the root, not below the prefix) | mcp | tools come from the OpenAPI document; `POST /mcp` accepts API tokens only, never the session cookie |
| `GET /pulse/status`, `POST /pulse/test` | pulse | |
| `/webhooks`, `/webhooks/{id}`, `/webhooks/{id}/test`, `/webhooks/{id}/rotate-secret`, `/webhook-deliveries`, `/webhook-deliveries/{id}/retry`, `/event-types` | webhooks | versioned; create and rotate-secret answer with `secret`, which is shown only then |
| `GET /terralink` | terralink | what the Link serves, its resource types and their attributes |
| `/spaces`, `/spaces/{id}`, `/spaces/{id}/members`, `/spaceman/*`, `/channels`, `/chat-accounts`, `/me/chat-accounts`, `/clients/{id}/policy` | spaces | versioned; `{id}` is an ID or a slug |
| `/tasks`, `/tasks/{id}`, `/tasks/{id}/*`, `/spaces/{id}/tasks`, `/activity`, `/overview` | board | `{id}` is an ID or a key such as `ORB-42`. Decisions take the `revision` and `version` somebody looked at and answer 409 or 412 when it changed; they refuse API tokens. `file_ids` of a proposal are its files: left out in a change, they stay. `GET /tasks/{id}/files/{file}` downloads one. `result` and `handed_files` of a task are only there for a reviewer's session, and `GET /tasks/{id}/files/{file}` serves the latter to nobody else; `POST /tasks/{id}/releases` takes `after`, the number of releases somebody saw, so that sending it twice releases once, and `place`, the `id` that `GET /tasks/{id}/releases` showed: if the place changed, it answers 409 and nothing is posted |
| `/conversations`, `/conversations/{id}/*`, `/spaces/{id}/ask`, `/spaces/{id}/questions/{question}`, `/spaceman/asking`, `/assistant`, `/notifications` | chat | `GET /conversations/{id}/stream` streams an answer while it is written; `GET /conversations/{id}/files/{file}` downloads a file. A question to a project's space is read by the account that asked it |

A disabled module's endpoints are not registered and answer 404 as a problem.
