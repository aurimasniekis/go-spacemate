# Claude Code

The assistant is [Claude Code](https://code.claude.com), started for each
request without a terminal.

Claude Code is Anthropic's program, under Anthropic's own terms. It is not part
of SpaceMate, and no image of SpaceMate contains it.

## Where the program comes from

The first of these:

1. the program under Settings, Assistant (**Program**), if you name one;
2. the one SpaceMate downloads, if `SPACEMATE_CLAUDE_DIR` is set. The published
   image sets it;
3. `claude` from the `PATH` of the server.

For the third, install it on the server:

```sh
npm install -g @anthropic-ai/claude-code
```

## The download

| Variable | In the file | |
| -------- | ----------- | - |
| `SPACEMATE_CLAUDE_DIR` | `claude.dir` | where the versions are kept; in the image `/claude-code` |
| `SPACEMATE_CLAUDE_VERSION` | `claude.version` | `stable` (the default), `latest` or an exact version such as `2.1.351` |

SpaceMate downloads from Anthropic's release host, `downloads.claude.ai`, over
HTTPS, and checks the size and SHA-256 of every version against its release
manifest. It does so once the assistant is turned on, then looks every 15
minutes for a new version. An update happens beside the requests: they run the
version that is there until the new one is complete. A request with nothing
downloaded yet waits within its time limit, and says so if that is not enough.
A download starts from the beginning after 15 minutes or a failure, so the
connection needs about 360 KB/s.

The directory:

- is one of its own, not the data directory, and belongs in no backup. An empty
  one is filled again;
- belongs to the user the server runs as, and no group or other user may write
  in it, or it is refused. A Kubernetes `fsGroup` makes a volume writable by its
  group: then point the variable to a directory below the mount, which SpaceMate
  makes itself;
- must allow programs to run from it (no `noexec`).

A version is about 320 MB. Two stay, the current one and the one before, and a
third while a new one downloads: about 1 GB. A version that a long request still
runs, and those left from following another channel, can stay too, so allow
1.5 GB.

The program is the glibc or the musl build, whichever fits the system.

If something is wrong, the server starts and boards work all the same. The
assistant says that it cannot answer, **Try it** shows the cause, and the log has
it once. SpaceMate tries again by itself.

## Sign in

| Way | Credential |
| --- | ---------- |
| Token | what `claude setup-token` prints; uses a Claude subscription |
| API key | a key of the Claude Console; billed by use |
| Sign-in of the server's user | none. For trying it out on your own machine only: Claude Code tells the model the account's e-mail address then |

The stored credential is encrypted. The process gets it in its environment, with
a configuration directory of its own.

## What the process may do

- It has none of Claude Code's own tools: no shell, no files, no web. Pictures
  come with the prompt, and text files through a tool of SpaceMate.
- It reads no settings, plugins, skills or MCP servers of the machine.
- It works in an empty directory that is deleted afterwards.
- It gets a short list of environment variables. SpaceMate's own secrets are not
  among them.
- It has the tools below, which run inside SpaceMate with the rights of the
  person who asks, in the one space of the conversation.

These are properties of how it is started and of the tools. The instructions it
gets help it to behave, but nothing depends on them.

It runs as the same system user as SpaceMate. For another layer, use the
container, which is read-only and without privileges.

## Its tools

| Reads | Changes |
| ----- | ------- |
| the current thread and who takes part | propose a task, with files of the thread |
| the text of a plain text file in the thread, its first 40,000 characters | add files of the thread to a proposal of this person |
| tasks, their status and discussion, similar tasks | reword or withdraw a proposal of this person |
| counts and recent changes of the space | comment on a task for this person |
| documents you selected, if the [level](inquiry-role.md) allows | |
| | ask the [project's space](inquiry-role.md#asking-the-project-s-space) a question, once for a request |

There is no tool to approve, to reject, to file work in SpaceMan or to change a
permission. No token of SpaceMan is ever near the process.

## Limits

Under Settings, Assistant: time, turns and cost of a request, how many run at
the same time, and requests in an hour for a person and for a space. The page
shows what the last day cost, as Claude Code estimates it.

**Try it** asks one tiny question and shows what is wrong if there is no answer.
