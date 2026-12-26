# What the assistant may tell

A space has a level, and so has every channel. In a channel the lower one
counts, because everybody there reads the answer.

| Level | The assistant may use |
| ----- | --------------------- |
| Nothing | it does not answer; commands work |
| The board | tasks, their status and discussions |
| Board and project summary | also documents marked "summary" |
| Also documentation | also documents marked "documentation" |
| Also technical documents | also documents marked "technical" |

## Documents

SpaceMan's roles keep notes and documents in their memory. Under Settings,
Spaces you choose which files the assistant may read, such as `README.md` or
`docs/*.md` of the role `lead`, and from which level. What you did not choose
does not exist for it. A pattern stays within one directory.

Agents write these files. The assistant is told that they can be out of date,
and names the ones it used. SpaceMate adds the names of the documents it really
read below the answer.

What looks like a credential is removed from documents, from what its tools return and from its answers.

## Why it does not ask SpaceMan's agents

SpaceMan has no way yet to ask a question from outside without starting work.
Putting a question into the inbox would be a request for work, so SpaceMate
never does that. If a question needs somebody who looks at the code, the
assistant says that it does not know, and can propose an investigation, which
somebody reviews like every other task.

A read-only role for questions belongs in SpaceMan. What it would need is in
[What is left](implementation-plan.md).
