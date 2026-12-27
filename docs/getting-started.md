# Try it

With Go 1.27, Node 24 and pnpm 11 installed:

```sh
make demo
```

Open <http://localhost:8098>. Sign in with one of these accounts, all with the
password `demo-password`:

| Account | What to try |
| ------- | ----------- |
| `mara` | a reviewer: open the review queue and approve something |
| `tomas` | a member: propose a task, ask a question |
| `admin` | an administrator: look at the settings |
| `oskar` | disabled: cannot sign in |

<Shot name="home" alt="The home page with what waits for you and what happened last" />

SpaceMan and Slack are pretended, and so are the answers of the assistant. All
of it lives in `cmd/demo`, a program of its own that is not part of a release.
Everything is gone when you stop it.

To see real answers, use the Claude Code you are signed in to. This costs what
the questions cost:

```sh
make demo DEMO_FLAGS=-claude
```

Next: [Installation](installation.md).
