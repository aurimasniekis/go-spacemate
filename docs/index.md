---
layout: home
hero:
  name: SpaceMate
  text: Where people and agents meet
  tagline: Ask about a project, propose work and approve it. On the web, in Slack and in Telegram. SpaceMan's agents do the rest.
  image:
    src: /logo.svg
    alt: ''
  actions:
    - { theme: brand, text: Installation, link: /installation }
    - { theme: alt, text: Try it with demo data, link: /getting-started }
    - { theme: alt, text: GitHub, link: https://github.com/aurimasniekis/go-spacemate }
features:
  - title: A board for every space
    details: Propose, discuss, ask back and follow what SpaceMan does with it.
    link: /task-boards
  - title: A person approves
    details: Only a signed-in reviewer can, and only the text they looked at. No chat message, token or model can.
    link: /approvals
  - title: An assistant with clear limits
    details: Claude Code answers from the board and the documents you select. It has no shell, no files and no way to approve.
    link: /inquiry-role
  - title: In the threads you have
    details: Mention it in Slack or Telegram. It reads that thread and leaves alone what is not addressed to it.
    link: /slack-thread-model
  - title: Delivery you can trust
    details: An approved task reaches SpaceMan once, also after an outage or a restart. When that is uncertain, a person decides.
    link: /spaceman-integration
  - title: One binary, one file
    details: With an API, an MCP server, webhooks, Pulse and Terraform. Turn off what you do not need.
    link: /configuration
---

## See it

![The board of a space](/screenshots/board.png)

**Review.** Everything that waits, with the keyboard if you like.

![The review queue](/screenshots/review.png)

**Approve.** You see exactly what SpaceMan gets.

![The approval dialog](/screenshots/approve.png)

**Discuss where you are.** A Slack thread that became a proposal.

![A Slack thread in SpaceMate](/screenshots/slack-thread.png)

**Ask.** Answers name the documents they come from.

![A question and its answer](/screenshots/chat.png)
