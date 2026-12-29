# Conversations

A conversation is a chat on the web, a thread in Slack, or a chat, group or
topic in Telegram. It belongs to one space. The space comes from the channel or
from what the person chose, never from the words of a message.

<Shot name="chat" alt="A question on the web, its answer with a source, and how it was answered" />

## From a request to an answer

1. A message that is addressed to SpaceMate is stored. The platform is told
   that it arrived only after that.
2. Requests of one conversation are answered one after the other. Different
   conversations are answered at the same time.
3. SpaceMate reads the discussion, and looks up what this person may do here.
4. Claude Code answers with the [tools it has](claude-headless.md).
5. The answer is stored, and sent from there.

After a restart it goes on with what was not answered. The same message is
answered once, however often the platform sends it. The same request makes one
proposal, even if it has to be tried twice.

## What the assistant reads

The discussion, with the names of who wrote what, and the request apart from it.
Only the request asks for something. What others wrote before is information.

A long discussion keeps its first and its latest messages word by word and gets
a summary of the middle. If part of it could not be read, the assistant is told
so, says so, and proposes nothing from half a discussion.

## Without the assistant

These work also when it is turned off: `task` *what you need*, `tasks`,
`status ORB-42`, `mine`, `space`, `spaces`, `new`, `cancel`, `help`.

## Sending files again

An upload goes with one message. When the answer to a send is lost, sending the
same text with the same files again returns the conversation and does not repeat
the message. With other text or other files the request is refused, and the
problem's `errors` name the file: `sent_already` or `not_there`.

## Who can read it

Conversations on the web and direct messages belong to the person who has them.
Threads of a channel can be read by the space's reviewers and by the members who
wrote in them. An administrator can open somebody's conversation to find a
fault; that goes into the audit log.

A file of a conversation is for whoever can read the conversation, and nobody
else. Opening somebody's conversation to find a fault shows the names and sizes
of its files, not their content. An API token that is narrowed to some spaces
sees no conversation of another space, or of none.

You can delete your conversations, and their files go with them. Tasks that came
from them stay, with the files that are in the task.
