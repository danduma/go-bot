# Channels

Kami can take part in Telegram, Slack and Discord chats as the assistant of the
account owner. It has a private chat with you, and it can join groups with other
people. Set it up under **Settings → Accounts → Channels**.

## Connect a bot

| Service | What you create | What Kami needs |
| --- | --- | --- |
| Telegram | A bot with [@BotFather](https://t.me/BotFather) | Bot token |
| Slack | An app with Socket Mode and the bot scopes listed on the settings page | Bot token (`xoxb-`) and app-level token (`xapp-`) |
| Discord | An application with a bot and the Message Content intent | Bot token |

The settings page lists the steps. Kami opens every connection itself, so it
needs no public address or webhook.

When the bot is connected, the page shows a pairing message such as
`/start` followed by a code. Send it to the bot in a private chat. This proves which chat
account is yours. Until then the bot answers nobody.

## Add it to a group

1. Add the bot to a group or channel.
2. Kami asks you privately what you want it to do there.
3. Answer in your own words, for example "answer questions about the launch and
   tell me when someone needs a decision from me". Kami saves the answer as its
   instructions for that group.

Until you answer, Kami does not take requests from other people there. If
someone mentions it, it says once that it is waiting for you. You can read and
change the instructions on the settings page, or by telling Kami in your private
chat.

For every group you can also set:

- **Whom it answers:** anyone who mentions it (default), anyone whenever it can
  help, or only you.
- **What it may use:** your memory and past chats, files and commands on the
  Host, and each [connected account](connections.md). All are off at first.
- **Mute**, which keeps the settings but stops all answers.

## What Kami knows in a group

Every turn tells the agent which service and group it is in, that it represents
you, who has written there, and which messages come from you. People are told
apart by their account on the service, so a person who copies your name is still
someone else. The agent is told not to pretend to be you, not to commit you to
anything your instructions do not allow, and not to reveal private information.

These instructions guide the model, but the limits do not depend on them:

- A group session gets only the tools you turned on for that group. Your
  profile, memory and other chats are not in its context.
- Each chat has its own session and folder.
- Approvals and questions about permissions go to you privately, never to the
  group.
- An account connected with an API key or your own app can only be read from a
  group. An account that uses a service's MCP server brings all of its tools,
  including those that make changes. The settings page says so next to the switch.

Anything you turn on for a group can be used, and repeated, by everyone in it.
Commands can read everything on the Host.

## Limits

- Channels work while the Host runs. After a restart, Kami reads what it missed,
  up to 2,000 messages in each Slack or Discord chat, except replies inside
  Slack threads and messages inside Discord threads.
- With Telegram's privacy mode on, a bot sees only group messages that mention
  it or reply to it. Send `/setprivacy` to @BotFather, choose **Disable**, and
  add the bot to the group again.
- Message text, names and files from these chats are stored on the Host.
  Removing a chat or a bot deletes them.

## For developers

`internal/channels` holds the service: storage, pairing, delivery and the
channel prompt. `internal/host/channels.go` builds the restricted agents. Each
service has a protocol client under `thirdparty/`, and an `Adapter` in
`internal/channels/adapters.go` that turns its events into the shared types. The
HTTP interface is in [the API reference](api.md#channels-and-connections).
