# What is SpaceMate?

[SpaceMan](https://github.com/aurimasniekis/go-spaceman) runs coding agents in
spaces, one for each project. SpaceMate is where people meet them: they ask about
a project, propose work, and decide what the agents get to do.

It runs on your own machine: one program with its interface inside, and one
SQLite file.

<Shot name="home" alt="The home page with what waits for you and what happened last" caption="Home: what waits for you, and what happened." />

## How it works

1. **Ask or propose.** On the web, in a [Slack](slack.md) thread, in
   [Telegram](telegram.md) or [Discord](discord.md), or from an
   [MCP client](mcp.md). The [assistant](conversation-model.md) answers, and turns a discussion into a
   proposal.
2. **Review.** Everything proposed waits on the [board](task-boards.md) of its
   space. People discuss it and ask back.
3. **Approve.** A signed-in reviewer [approves](approvals.md) the exact text.
   Nobody and nothing else can.
4. **Follow.** The task goes to the [inbox of the space](spaceman-integration.md)
   once. The board shows what SpaceMan does with it, until it is done.

## What it is not

- Not a replacement for SpaceMan. Agents, runs and their work stay there.
- Not a planning tool. There are no sprints, points or workflows to build.
- Not a listener. In a chat it reads what is addressed to it, and the thread that
  belongs to it.
- Not a way around people. The assistant cannot approve, and has no shell and no
  files.

Next: [try it](getting-started.md), or a [tour](tour.md) in pictures.
