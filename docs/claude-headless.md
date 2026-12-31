# Claude Code

The assistant is [Claude Code](https://code.claude.com), started for each
request without a terminal. The image that `docker compose up --build`
makes contains it. Otherwise install it on the server:

```sh
npm install -g @anthropic-ai/claude-code
```

If it is not in the `PATH`, say where it is under Settings, Assistant.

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
