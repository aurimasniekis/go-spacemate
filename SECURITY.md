# Security policy

## Reporting a vulnerability

Please do not open a public issue for security problems.

Report vulnerabilities privately through GitHub: on the repository page open
**Security → Advisories → Report a vulnerability**. Include the affected
version or commit, the problem and its impact, and steps to reproduce it.

You will get an acknowledgement, and the advisory is used to agree on a fix
and a disclosure date. Please give a reasonable time to release a fix before
disclosing publicly.

## Supported versions

Security fixes are made on the `main` branch and, once there are releases, in
the latest one.

## The model

- **Approval** needs a session on the web, the right to review in that space, and
  the revision the reviewer looked at. Tokens, channels and the assistant cannot
  hold that right.
- **Spaces are separate.** A conversation has one space, chosen by the channel or
  the person. Every tool looks up again what this person may do there.
- **What others write is data.** Messages, tasks and documents can contain
  instructions. The assistant is told to ignore them; what protects you is that
  its tools cannot approve, send, run or reach another space. It can still be
  talked into a bad proposal or a wrong answer, so read what you approve.
- **Claude Code** runs without tools of its own, in an empty directory, without
  the server's secrets, but as the same system user. Use the container for a
  stronger wall. What it reads goes to Anthropic.
- **Secrets** are encrypted with the master key and never returned. SpaceMate
  uses two SpaceMan tokens, so that reading cannot write.
- **Results of agents are internal.** Only reviewers with a session on the web see
  them, without what looks like a credential. What the requester gets is a text
  that such a reviewer released.
- **Files** are never run or unpacked. What a file is comes from its content, not
  from its name. Only PNG, JPEG, GIF and WebP that could be opened count as
  images; anything else is only a download, also HTML and SVG.
  Location data and other metadata are removed from JPEG, PNG and WebP, and what
  looks like a credential from plain text. An image that is too large to be
  opened is only a download; its metadata is removed all the same. **All other
  files are kept as they are and marked as not checked**: GIF, PDF, Office,
  archives, video, HEIC, and images that are damaged. They can hold a position,
  an author or a secret. A file is only given to whoever may open what it hangs
  on, asked at every download. Who may see a task may open its files, and after a
  move only the new space can. An approval counts for the files the reviewer was
  shown, and the dialog names those that are not checked. After it SpaceMan gets
  the files as they are. A browser shows only the images; everything else
  it saves, with a neutral type, `nosniff` and a sandboxing content policy.
- **Logs and events** contain no message texts and no credentials.

## Scope

Of particular interest:

- authentication, session, CSRF or setup-token weaknesses,
- an account, API token, MCP client or Terraform run doing more than its
  permissions allow,
- a task that reaches SpaceMan without the approval of a signed-in reviewer,
- an answer that tells a channel or person about a space, task or document they
  may not see,
- the assistant doing something its tools do not allow,
- operations of a disabled module that still answer,
- exposure of stored secrets, tokens or webhook signing secrets,
- server-side request forgery through webhook or identity provider URLs,
- tampering with the audit log going undetected.
