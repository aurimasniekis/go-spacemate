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
| `/tasks`, `/tasks/{id}`, `/tasks/{id}/*`, `/spaces/{id}/tasks`, `/activity`, `/overview` | board | `{id}` is an ID or a key such as `ORB-42`. Decisions take the `revision` and `version` somebody looked at and answer 409 or 412 when it changed; they refuse API tokens. `file_ids` of a proposal are its files: left out in a change, they stay. `GET /tasks/{id}/files/{file}` downloads one. `result` and `handed_files` of a task are only there for a reviewer's session, and `GET /tasks/{id}/files/{file}` serves the latter to nobody else until they are released; `POST /tasks/{id}/releases` takes `after`, the number of releases somebody saw, so that sending it twice releases once, and `place`, the `id` that `GET /tasks/{id}/releases` showed: if the place changed, it answers 409 and nothing is posted. See [Releases with files](#releases-with-files) |
| `/conversations`, `/conversations/{id}/*`, `/spaces/{id}/ask`, `/spaces/{id}/questions/{question}`, `/spaceman/asking`, `/assistant`, `/notifications` | chat | `GET /conversations/{id}/stream` streams an answer while it is written; `GET /conversations/{id}/files/{file}` downloads a file. A question to a project's space is read by the account that asked it |

A disabled module's endpoints are not registered and answer 404 as a problem.

## Releases with files

A release can have up to 20 of the task's `handed_files`, in the order they are
sent. They belong to the task then: who can see the task can download them, and a
later take-back in SpaceMan changes nothing.

1. `GET /tasks/{id}/releases` shows the place, and under `files` each file that is
   here, by its `id`. A `reason` says in words why it cannot go to that place.
2. `POST /tasks/{id}/releases` takes `files: [{id, sha256}]` as the reviewer saw
   them. SpaceMate first asks SpaceMan, for at most 10 seconds, whether each is
   still handed over. Text alone does not ask SpaceMan.

When a file cannot go, nothing is released. `detail` says why in words and names
the file; `errors` has `field: "body.files[i]"`, one for each such file, with this
`message`:

| Message | Status | Meaning |
| ------- | ------ | ------- |
| `taken_back` | 409 | it is not handed over any more, or is not what the reviewer saw |
| `not_there` | 409 | its content was removed here |
| `not_checked` | 503 | SpaceMan could not say it; try again, or release without files. When SpaceMan no longer links the item to a task, trying again does not help until somebody there links it again |
| `not_taken_there` | 409 | the place does not take it: no permission, too large, empty |
| `twice` | 422 | it is in the list twice |

Each of `releases[].files` has a `state` and a `reason`, for reviewers only. The
`state` of the release is that of its text.

| State | Of | Meaning | What a reviewer can do |
| ----- | -- | ------- | ---------------------- |
| `waiting` | text, file | on its way | wait |
| `posted` | text, file | there | |
| `unclear` | text, file | it may be there | `posted` or `post_again` |
| `failed` | text, file | it was not posted | `post_again` |
| `not_posted` | text, file | there is no place, or it is not allowed any more | `post_again` when `can_post` |
| `withheld` | file | taken back before it was sent; only reviewers see that it was there | |

A text that is `posted` with a file that is `failed` is a finished release.
`POST /tasks/{id}/releases/{release}` decides about all of it at once: `posted`
says that everything unclear is there, `post_again` posts what is not `posted` or
`withheld`. While something is `waiting` it answers 409. The managers of the space
get the notification `release_failed` about the text, or `release_incomplete` about
files.

### How it is posted

A release with files has a queue of its own, for three at once, so an upload that
is stuck holds up no message. It goes in steps: a step is one message or one
upload, and is stored before it starts.

- The server stops in a step: that step is `unclear`, and is not done again by
  itself. An upload that nobody sees yet is done again. Nothing follows a text that
  is unclear; files after an unclear file go on.
- Before every step SpaceMate looks whether the place is still the one that was
  shown and allowed, and whether a file was taken back.
- The platform refuses a message with files: the text goes alone, and then each
  file by itself, in its plainest form. What is refused again is `failed`.
- The connection breaks before the platform got all of a file: it was not posted,
  and is sent again, up to eight times and for a day.
- A file ends `failed` or `not_posted` while the text is there: one line in the
  thread says how many files could not be posted and that they are on the task
  page. It does not name them, and it is said once for a release. A `withheld`
  file is not counted, and nobody but reviewers sees a trace of it.

| Place | Text and files | Limits |
| ----- | -------------- | ------ |
| Web chat | one message | |
| Slack | the text, then the files, up to 10 in a message. Slack does not say which message it made of files, so a text among them could not be found again | needs `files:write`; no empty file |
| Discord | one message if the text fits, up to 10 files | 20 MB a file, 24 MB a message; needs Attach Files |
| Telegram | photos or documents, an album of up to 10. The text is the caption up to 1,024 characters | 50 MB a file; a photo up to 10 MB |
