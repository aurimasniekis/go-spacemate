# Changelog

This project follows [Semantic Versioning](https://semver.org).

## Unreleased

## 0.4.0 - 2027-01-02

- Files that an agent hands over in SpaceMan for the requester are on the task,
  for reviewers only. This needs SpaceMan 0.1.35 or later; with an older one
  nothing changes, and Settings, SpaceMan says so. One that is taken back there
  is hidden here and deleted a week later; with a SpaceMan after 0.1.35, which
  says what was taken back, it is deleted at once
- A reviewer can release them with the text for the requester, in **Tell the
  requester** or over the API. They are then on the task for everybody who can
  see it, and are posted where the text is: in Slack, Discord, Telegram or the
  web chat. Nothing is posted twice; what may or may not be there is for a
  reviewer to say. The thread hears how many files could not be posted
- Slack needs the new permission `files:write` for that, and Discord **Attach
  Files**: add it and install the app again, or give it to the role of the bot.
  Without it the text is posted, and the task says that the file was not
- The inbox token needs `attachment:read_own` for them. SpaceMan cannot add a
  permission to a token, so make a new one: a new token does not see the items the
  old one filed, so the progress of tasks already in SpaceMan becomes unknown.
  Replace it while few tasks are open
- The upgrade changes the database (migration 0010), after a snapshot into the
  data directory. 0.3.0 can't open it afterwards

## 0.3.0 - 2026-12-31

- In a Slack or Discord thread that SpaceMate takes part in, the only person
  writing there needs no mention after the first. As soon as another person has
  written in the thread, everybody needs one again. A mention never waits for
  the thread to be read, so its answer can come before the one to an earlier
  message without a mention
- Slack: an app that is installed already needs the events `message.channels`
  and `message.groups`: add them under **Event Subscriptions** and save. It need
  not be installed again if it has the permissions of the manifest; if Slack asks
  you to, do it. Slack then sends SpaceMate every message of the channels the bot
  is in; what is not for it is dropped, not stored
- Discord needs the Message Content Intent, which the setup asks for
- Without the events in Slack or the intent in Discord, a mention is needed as
  before
- While a question to a project's space waits, the message of whoever asked has
  a ⏳ in Slack and Discord and a 👀 in Telegram. It needs no new permission;
  where reacting is not allowed, nothing is shown
- Upgrading from 0.2.0 changes the database (migrations 0008 and 0009), after a
  snapshot into the data directory. 0.2.0 can't open it afterwards: to go back,
  restore the snapshot, which loses what was written since

## 0.2.0 - 2026-12-31

- The assistant can ask a project's space in SpaceMan what the board and the
  documents do not answer, and posts the answer later in the same conversation.
  In an open channel a member of the space can allow the question of somebody
  else with a reaction. On the web a waiting question can be canceled, and the
  conversation says so. Not tried with a real SpaceMan yet
- Asking is off until you set it up, and without that nothing changes: it needs
  a third SpaceMan token, the one for asking, under Settings, SpaceMan, with a
  grant for each space, and inquiries turned on for the space in SpaceMan
- Allowing with a reaction needs more on two platforms; without it only members
  ask. Slack: add the permission `reactions:read` and the event `reaction_added`
  to an app that is installed already, and install it again. Telegram: make the
  bot an administrator of the group. Discord needs nothing
- Terraform contract 1.1.0: whoever pins its digest must change the pin. The next
  plan shows a difference for managed `assistant` settings, which one apply
  settles
- Upgrading from 0.1.1 changes the database. A large one takes a few seconds and
  needs free space for the write-ahead log, about 270 MB for a database of
  390 MB, besides the snapshot that is made before

## 0.1.1 - 2026-12-31

- SpaceMate downloads Claude Code itself, checks it and keeps it up to date, so
  the published image has a working assistant. `SPACEMATE_CLAUDE_DIR` says where
  and `SPACEMATE_CLAUDE_VERSION` which (`stable`, `latest` or a version). Claude
  Code comes from Anthropic under its own terms and isn't part of SpaceMate
- The image is based on distroless `base-nossl`, because Claude Code needs glibc,
  and has a second volume, `/claude-code`; allow 1.5 GB for it
- The `claude` image target is gone. If you built it, use the default image with
  the second volume: see "Upgrade" in the installation guide

## 0.1.0 - 2026-12-31

First version.

- Boards for SpaceMan spaces with review, approval and delivery to the inbox
- An assistant with Claude Code, on the web, in Slack, Telegram and Discord
- Accounts have an e-mail address, and Slack can link people by it
- Boards use the whole width of the window
- Activity and the Review queue use the whole width, and switching between
  settings pages does not shift them
- MCP server, webhooks, Pulse events and Terraform resources
- A webhook says who added it, and the dialogs that disable or delete an account
  list its webhooks, which keep sending
- Demo with a pretended SpaceMan and Slack
- A logo of its own, related to the SpaceMan logo; sign-in and setup show it
- Long words wrap in task titles, in "Done when" and in the dialogs about a task,
  so they stay on the page
- The interface uses ts-x-ui 0.6.0: every page has its scrollbar where
  scrollbars take room, so centred pages do not jump sideways, also when a
  dialog opens with reduced motion, and times are shown in the time zone set
  under Settings, General
- Renamed time zones are listed under their current names, such as
  Asia/Kolkata; a zone saved under an earlier name stays as it is
- When a session ends, a dialog asks to sign in again and keeps what was typed;
  forms and dialogs do not say afterwards that it did not work. With
  two-factor sign-in the dialog asks for the code too and the page stays
- A form that is refused moves the focus to the first wrong field, and Save asks
  the server again each time
- When the list of tasks cannot be loaded again, it says so above the rows and
  offers to try again
- A task that could not be saved after its dialog was closed is named in a
  message; a save sent with Enter that fails leaves the focus where it was
- A limit for an API token that is negative, not a whole number or above
  100,000 is refused at the field; the field says that 0 or empty means no limit
- A message about something you sent is not shown to somebody who has signed in
  since
- A taken username is marked at its field, and a task that could not be saved
  with the button gets the focus back there
- The form of another account says that a new password does not end their API
  tokens
- When the place a result would be posted cannot be loaded, the task says why
  "Try again" is off
- Chat replies and the date the assistant is told use the time zone set under
  Settings, General; UTC when none is set
- A first message that fails after "New" or another page was opened is reported
  as not sent
- Text kept while a page was left does not come back a second time after going
  Back to that page
- A conversation deleted in another window is reported as gone and
  leaves the list, also on an open page
- The demo knows time zone names on systems without time zone files
- A toast is above an open dialog and can be used there
- A change made before a page's first live connection reaches the page at once,
  not after the next change or a reload
- Storage for files of every type, with limits under Settings, Files. Location
  data is removed from JPEG, PNG and WebP, and credentials from plain text. Images
  that need too much memory are kept as downloads
- Files of any type can be sent in the web chat, up to the limits under Settings,
  Files. Images are shown, everything else is a download. Why a message cannot be sent yet is said
  above the message box. Sending again after a lost answer does not repeat the
  message
- Tasks have files: the requester and the reviewers add and remove them until the
  task is decided. They are part of a revision, so an approval counts only for the
  files the reviewer saw, and the dialog names those that could not be checked.
  They move with the task and stay when the conversation is deleted
- SpaceMan gets the files of an approved task. This needs the permission
  `attachment:write` for the inbox token: until it is there, tasks with files
  wait. When SpaceMan does not take a file, the reviewer reads which one and why,
  and can send the task without its files.
- Reviewers see the result that the agents wrote for a task, and can tell the
  requester what came of it. The text they release is on the task and is posted
  where the task was asked for, once, and only where the dialog said: if that
  changed or stopped being allowed, it is not posted. When it could not be
  posted, they read why
- The assistant sees up to 5 pictures of a request and its discussion, reads plain
  text files, and knows the name, type and size of all others. Its proposals get
  the files of the request, and it can add files to an open proposal. SpaceMate
  itself names the files of a proposal under the answer
- Files from Slack: with a mention, a direct message, a thread and the shortcut.
  The Slack app needs the new permission `files:read`; everything else works
  without it
- Files from Telegram: photos, documents, voice, audio and video, also of the
  message replied to. An album in a direct message is one request
- Discord: a bot that answers mentions in threads, direct messages, `/spacemate`
  and "Create a task" on a message, on several servers at once, with files. It
  needs no public address. In a new Discord channel only members of the space may
  ask until an administrator opens it
- A channel can be limited to the members of its space, also when the space is
  open to whoever is in a channel
- Files that are not taken are named under the answer with the reason
- A file that was sent in a conversation and is then chosen for a task, or the other
  way round, is refused with the right reason
- The list of conversations does not miss some when there are many newer ones
  that the person may not see
- On a phone, a conversation fills the screen and scrolls inside, so the newest
  message and the box to write in are both seen
- The reason typed to open somebody else's conversation is not lost when the
  conversation is loaded again
- "Try again" on a picture keeps the keyboard's focus, and a small picture that
  does not load keeps its place
- The list of tasks is not dimmed each time it is loaded again in the
  background
- A very slow download is ended in the end, after about an hour for the largest
  file
- An API token that is narrowed to some spaces lists all of their conversations,
  and does not hear of deleted conversations of other spaces
- An API token that is narrowed to some spaces does not read its owner's
  private conversations of other spaces
- A name in code after a mentioned first line of a private key does not take
  the rest of a text file with it
- A half-typed number is not sent: the field says to complete it or clear it
- An open dialog or form keeps the record it was opened for, and does not save
  over a newer change; what was typed stays
- A task, board or conversation that is shown stays, with a notice, when loading
  it again fails; for a task or conversation the notice has a button to try
  again
- What is written while a comment or message is being sent is not cleared, also
  when the message opens a new conversation
- A board stays with its space when the address of the space changes: the
  address follows, and an open dialog or drawer keeps what was typed
- Deleting a conversation goes back to the list
- A role change does not add a person who is not a member: the space settings
  refresh the list and say so. In the API, send `If-Match: *` for the same
- The image with Claude Code has the certificate authorities, so it can reach
  HTTPS addresses: SpaceMan, Pulse, sign-in, the chat platforms and webhooks
- A check of SpaceMan that fails says why, such as "the certificate is not
  trusted", and the server log names the cause; the log also says why a
  connection to Pulse, Slack or Discord failed
