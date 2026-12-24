<p align="center"><img src="docs/logo.svg" width="76" alt=""></p>
<h1 align="center">Mailr</h1>
<p align="center">Email on your own server, or without one: fast search, three panes, access for AI assistants.</p>
<p align="center">English · <a href="README.de.md">Deutsch</a></p>

<p align="center">
<a href="https://github.com/Dschonas04/mailr/releases/latest"><img src="https://img.shields.io/github/v/release/Dschonas04/mailr?style=flat-square" alt="Release"></a>
<a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue?style=flat-square" alt="License: MIT"></a>
<a href="https://github.com/Dschonas04/mailr/pkgs/container/mailr"><img src="https://img.shields.io/badge/ghcr.io-dschonas04%2Fmailr-2496ED?style=flat-square&logo=docker&logoColor=white" alt="Container image"></a>
<img src="https://img.shields.io/badge/platforms-Web%20%7C%20Windows%20%7C%20macOS-555?style=flat-square" alt="Platforms">
</p>

<picture>
<source media="(prefers-color-scheme: dark)" srcset="docs/bilder/postfach-dunkel.png">
<img alt="Mailr showing folders, message list and an open message" src="docs/bilder/postfach-hell.png">
</picture>

Mailr handles several IMAP mailboxes in the browser, as a Windows program and as a Mac app. It is one Go program with SQLite and needs no other services. **The interface is in German.** Version 0.3 is new: try it first with a mailbox whose messages also stay on the mail server.

- Three panes as in Thunderbird: folders, list, message. Keyboard shortcuts, drag and drop, undo after moving
- New mail arrives through IMAP IDLE, all other folders are compared every 5 minutes
- Reply, forward, attachments, signature, drafts, address suggestions from your own mail
- Several sender addresses per mailbox; replies come from the address the mail was sent to
- Undo sending for a few seconds, and a question if you mention an attachment but forgot it
- Unsubscribe button for newsletters, tracking pixels are blocked and counted
- Calendar: invitations in messages are added on their own, reply with yes, maybe or no; month, week and list, reminders, subscription for your phone
- A date in the text of a message becomes an appointment with one click
- OpenPGP: encrypt, sign, decrypt and verify, compatible with GnuPG and Thunderbird
- Rules: a search and a target folder
- A page with figures about your mail, and confetti once the inbox is empty
- Images from other servers load only after a click, scripts in messages never run
- Sign-in through Keycloak or local accounts; each person sees only their own mailboxes
- MCP server so that an assistant can search and sort, but never send or delete

## Try it

    go run . -demo

Starts with sample messages on http://127.0.0.1:8460, no real mailbox needed.

## Windows and Mac

Get `Mailr-Setup.exe` or `Mailr-mac-arm64.dmg` (Apple Silicon) from the [latest release](https://github.com/Dschonas04/mailr/releases/latest). On first start Mailr asks where your mail should live:

- On this computer: no server. Mail, search and rules run here while Mailr is open. The key for the passwords is kept in the keychain (Mac) or under DPAPI (Windows).
- On the Mailr server: a window onto Mailr in the browser, the same state everywhere.

The programs are not signed with a developer account, so Windows and macOS show a warning the first time. On the Mac: System Settings, Privacy & Security, Open Anyway. Checksums are in `SHA256SUMS.txt`.

## Run it on a server

    curl -O https://raw.githubusercontent.com/Dschonas04/mailr/main/docker-compose.yml
    docker compose up -d
    docker compose logs mailr    # link for creating the first account

The image `ghcr.io/dschonas04/mailr` is built for amd64 and arm64. Settings go into an `.env` next to the compose file, see [.env.beispiel](.env.beispiel). Put a proxy with TLS in front.

Add mailboxes in the settings. Gmail and iCloud need an app password. Accounts that only allow OAuth (Microsoft 365) do not work yet.

| Variable | Meaning |
|---|---|
| `MAILR_PORT` | default 8460 |
| `MAILR_DATEN` | folder for database, index and originals |
| `MAILR_SCHLUESSEL` | 64 hex digits, encrypts the mailbox passwords (AES-256-GCM) |
| `MAILR_KI_ADRESSE`, `MAILR_KI_MODELL`, `MAILR_KI_SCHLUESSEL` | language model with an OpenAI-compatible API, e.g. llama-server |
| `MAILR_SSO_AUS=1` | switches sign-in off if you have locked yourself out |

Messages are stored unencrypted in the data folder.

## Calendar

![Month view with appointments and public holidays](docs/bilder/kalender.png)

Mailr reads the ICS files in your messages, except those in spam. An invitation stays open until you answer it, and only then does it remind you. Only the sender or organiser of an appointment can move or cancel it. Repeating appointments keep their time across daylight saving. Public holidays are the nationwide German ones.

Under settings, Mailr creates a secret address that phones and other calendars can subscribe to. There is no CalDAV: changes made on the phone do not come back.

## Encryption

Create an OpenPGP key under settings or import your own. The lock in the compose window appears once your sender address has a key, and works once there is a key for every recipient. Mailr offers to adopt a sender's key when a message brings one along. Compare the fingerprint by phone before you rely on it.

- Private keys are stored encrypted with `MAILR_SCHLUESSEL`. Decryption happens on the server, so whoever runs it can read along. On your own computer that is only you.
- Sender, recipients and time stay visible, the subject is encrypted. Drafts are stored unencrypted.
- Search and assistants only see the header of encrypted messages. Appointments taken from them show up as "Beschäftigt" (busy) for assistants and in the calendar subscription.
- S/MIME is not supported.

## Search

![Searching for rechnugn~ finds Rechnung](docs/bilder/suche.png)

All parts have to match. Case, accents and the spelling of umlauts do not matter.

| Input | finds |
|---|---|
| `inv` | words that start like this |
| `"open invoice"` | the words in this order |
| `monitor ODER screen` | either one (`ODER` is German for or) |
| `-newsletter` | messages without the word |
| `*number` | also inside a word |
| `invocie~` | despite the typo |
| `=invoice` | exactly this word |
| `von:` `an:` `betreff:` `text:` `datei:` | only in sender, recipient, subject, body, file name |
| `nach:2026-09-01` `vor:1.10.2026` `am:2026-09` `nach:7t` | after, before, on; `7t` is seven days |
| `ist:ungelesen` `ist:markiert` `ist:beantwortet` `hat:anhang` `groesser:5mb` | unread, starred, answered, has attachment, larger than |
| `in:` `konto:` | folder, mailbox |

The package `suche` keeps an inverted index in memory. Two super-indexes sit on top of it:

1. Every 64th word of the sorted dictionary. A prefix is looked up there first, then at most 64 words remain to be checked.
2. For each block of 128 messages in a posting list, the last number and the fields in which the word occurs. Intersections start with the rarest word and skip whole blocks in the other lists without unpacking them.

Typos and word parts use an index of letter trigrams. Measured with 200,000 generated messages on 4 cores of a virtual machine (`go test -bench . ./suche`):

| Search | Hits | Time |
|---|---|---|
| rare word | 40 | 5 µs |
| phrase | 40 | 13 µs |
| typo | 40 | 0.6 ms |
| common word | 92,487 | 10 ms |
| prefix found in almost every message | 196,313 | 72 ms |

## Your mail in figures

![Page with received and sent mail, times of day, weekdays and most frequent senders](docs/bilder/zahlen.png)

Evaluated inside Mailr only, nothing is sent anywhere.

## Access for assistants (MCP)

Create a key in the settings under "KI-Zugang". The command for Claude Code is shown there. Address: `/mcp` (Streamable HTTP).

| Access | Tools |
|---|---|
| read | `mails_suchen`, `mail_lesen`, `ordner_liste`, `absender_zaehlen`, `regeln_liste`, `termine_liste` |
| read and sort | also `mails_verschieben`, `mails_markieren`, `regel_anlegen`, `entwurf_anlegen` |

Assistants cannot send, delete or move anything to trash or spam: a message may contain instructions that a model follows. What an assistant reads goes to its provider.

## Tests

    go test -race ./...
    go test -fuzz FuzzNachricht .
    go test -fuzz FuzzLies ./suche

Search is compared with a plain search without an index, using random queries. Synchronising, moving and sending run against an IMAP and SMTP server in the same process.

## Contributing

Bugs and ideas are welcome as [issues](https://github.com/Dschonas04/mailr/issues), vulnerabilities [in private](SECURITY.md). Please read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request.

## License

MIT. Icons by [Lucide](https://lucide.dev) (ISC).
