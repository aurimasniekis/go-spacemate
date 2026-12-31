# MCP

Assistants such as Claude Code can work with the boards through the MCP server.

1. Start SpaceMate with `SPACEMATE_FEATURES_MCP=true`.
2. Make an API token under Settings, API tokens. Give it only the permissions
   the client needs: `spaces:read`, `tasks:read`, `tasks:propose` and
   `assistant:use` are enough for collaboration.
3. Narrow it under Settings, Client access: which spaces, how much the assistant
   may tell it, how often.

```sh
claude mcp add --transport http spacemate https://spacemate.example.com/mcp \
  --header "Authorization: Bearer <token>"
```

## Tools for collaboration

| Tool | |
| ---- | --- |
| `list_spaces`, `get_space` | the spaces of the token's owner |
| `list_tasks`, `search_tasks`, `list_similar_tasks` | |
| `get_task`, `get_task_status`, `get_task_comments` | by key, such as `ORB-42` |
| `create_task_proposal` | send an `idempotency_key`; the same key never makes a second task |
| `update_task_proposal`, `withdraw_task_proposal` | the owner's own proposals |
| `add_task_comment` | |
| `ask_space` | one question to the assistant, for up to a minute |
| `get_space_question` | a question the assistant asked the [project's space](inquiry-role.md#asking-the-project-s-space) |

When the assistant asks the project's space, the answer of `ask_space` has
`question` with an `id` and a `state`. The space answers later:
`get_space_question` gives the state, and the answer once there is one. It only
does so for the account that asked, when the token reaches the space and its
level is not below that of the question.

There is no tool to approve, reject or send a task, or to read conversations.

A token with more permissions also gets tools for administration, such as
settings and users. Under Settings, MCP you can offer reading tools only, turn
off single tools, and see every call.
