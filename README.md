# Mailroom

A personal mail client that runs on your Linux computer and opens in any browser, or as a [desktop app](#the-desktop-app).

## Set up with Docker

You need git and Docker with the compose plugin ([how to install Docker](https://docs.docker.com/engine/install/)). Everything else is built inside the container.

    git clone https://github.com/madpaura/mailroom.git
    cd mailroom
    mkdir -p data pst backup
    cp .env.example .env
    docker compose build
    docker compose run --rm mailroom passwd
    docker compose up -d

`passwd` asks you to choose the sign-in password. Mailroom will not start without one. Then open `https://<address of the Linux computer>:8420`; `hostname -I` shows the address. Your browser warns once about the certificate, because Mailroom made it itself.

The first build takes a few minutes because it compiles SQLite.

Your mail lives in `data`, outside the container, and Mailroom reads PST files from `pst`. To keep them on another disk, change the paths in `.env` before the first start and create those folders yourself. If `id -u` does not print 1000, put your own numbers in `.env` too; otherwise Mailroom cannot write to `data`.

Docker opens port 8420 to your whole network, even if the ufw firewall is on. Do not forward the port on your router; use a VPN to reach it from outside.

### First steps

1. Open the address of your Mailroom and sign in.
2. Settings, Accounts: add your address, POP3 and SMTP servers, then press Test. Gmail and Yahoo need an app password instead of your normal one. Outlook.com and Microsoft 365 will probably refuse, because Microsoft sign-in is not supported yet.
3. Settings, Import and export: start with your smallest PST, and keep the originals.

### Everyday commands

    docker compose logs -f                            # see what it is doing
    docker compose down                               # stop
    docker compose up -d                              # start; also starts by itself after a reboot
    git pull && docker compose up -d --build          # update, keeping your mail
    docker compose run --rm mailroom passwd           # change the password

## Bring in your PST files

Close Outlook first. Then in Settings, Import and export, either

- **upload** them from your PC's browser. Keep the tab open. If it stops, choose the same file again and it continues. The uploaded copy is deleted after a clean import; or
- **copy** them into the `pst` folder on the Linux computer (USB disk, network share) and press "Choose on the Mailroom computer". This is the better choice for very large files.

Each file is read once. The import copies every message, attachment and search entry into the database in `data`, and Mailroom never opens the PST again, so PST files do not slow it down. When the import shows "Finished" you can delete the copy from `pst`; keep the original somewhere as a backup.

Plan for free disk space of about twice the size of your PST files while uploading, and a little over their size afterwards. Imports survive a restart. Importing a file again adds nothing twice. Appointments and tasks go to the [calendar and task list](#calendar-tasks-and-invitations). Notes and journal entries are left out, and the import shows how many.

Did you import a file before Mailroom had a calendar? Turn on "Calendar and tasks only" and import it again. That skips the mail, so it is quick.

### Duplicates

With "Leave out duplicates" on, an email that is already in Mailroom is not added again, even when it comes from another PST file or lies in another folder. One copy stays, in your own folder if there is one, with the stars and labels of all copies. An email you sent and also received stays in both Sent and the Inbox.

Two emails count as the same when they have the same Message-ID, subject, sender and number of attachments. Emails without a Message-ID must have the same time, subject, sender, recipients and size.

For mail you imported before this option existed, press **Find duplicates** in Settings, Import and export. It shows how many extra copies there are and moves them to Trash, so you can check before you empty it.

## Export to PST

- **Some emails**: tick them and press the download button in the bar above the list.
- **A search**: press the same button above the results.
- **A folder** with its subfolders: right-click it (press and hold on a phone), Export to PST.
- **All mail**: Settings, Import and export.

The export runs in the background. When it is ready, download it from Settings, Import and export, and open it in Outlook with File, Open & Export, Open Outlook Data File. Large exports are split into files of up to 3 GB, oldest mail first. They are kept in `data/export` and take up space until you delete them on the same page.

Folders, formatting, pictures, attachments, read and unread, stars (as flags) and labels (as categories) are included. Contacts and rules are not.

## Behind nginx, under a sub-path

To open Mailroom at `https://your-server/mail/`, set these in `.env` and run `docker compose up -d`:

    MAILROOM_BASE=/mail
    MAILROOM_BIND=127.0.0.1

The second line means only nginx on this computer can reach port 8420.

Add this inside the `server { }` block of your nginx site, then run `sudo nginx -t && sudo systemctl reload nginx`:

    location /mail/ {
        proxy_pass https://127.0.0.1:8420;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_read_timeout 1h;
        client_max_body_size 200m;    # PST uploads and attachments
    }

Any path works, also deeper ones such as `/apps/mail`; use the same one in both places. nginx accepts Mailroom's own certificate as it is. Use https on the nginx site too, or your password and mail cross the network unencrypted.

If nginx runs in Docker as well, put both containers on one Docker network and use `proxy_pass https://mailroom:8420;`.

If you do not use Docker, add `-base /mail` to the `ExecStart` line in `~/.config/systemd/user/mailroom.service`, then run `systemctl --user daemon-reload && systemctl --user restart mailroom`.

## Search

Type words, or combine: `from:` `to:` `subject:` `filename:` `in:` `label:` `has:attachment` `is:unread` `is:starred` `before:2024-05-01` `after:` `older_than:1y` `newer_than:7d` `larger:5M` `"exact phrase"` `-without` `one OR two`.

For mail from any of several people, separate them with semicolons: `from:ann@example.com; bob@example.com`. This also works in From and To in the search options, with `to:`, `subject:`, `filename:`, `label:` and `in:`, and in the conditions of a rule.

Search also looks inside PDF, Word, Excel, PowerPoint, OpenDocument, text and saved email attachments, and names the file in which it found the word. Mailroom reads attachments in the background after an import, so with a lot of mail it takes a while until all of them can be found. Settings, General shows how many are left and can turn this off. Scanned pages without text and files with a password cannot be searched.

To do the same with new mail automatically, press **Create rule** above the search results or in the search options. The search becomes the rule's conditions, you choose what happens, and "Apply now" runs it on the mail you already have.

## Appearance

Press the palette in the top bar for themes. Colours, Pictures and Classic give Mailroom the look of Outlook on the web, in light or dark; Original look brings back Mailroom's own. The themes have the names Outlook uses, but the pictures are drawn for Mailroom.

Settings, Appearance has the themes too, and the font and background: a colour, one of the pictures that come with Mailroom, or your own. Transparency sets how much of it shows through. Your own picture is stored in the `data` folder.

The fonts are under the SIL Open Font License, see [THIRD-PARTY.md](THIRD-PARTY.md).

## Calendar, tasks and invitations

- **Calendar** has month, week, day and agenda views. Click an empty slot to add an event, or drag over the time it should take. Drag an event to move it, or its lower edge to make it longer. Events can repeat, remind you, and have guests, who get an invitation by e-mail.
- **Invitations** you receive show a card above the message with the time, what else you have then, and Accept, Maybe and Decline. The organizer gets your answer in the format Outlook, Google and others understand. Invitations from people you have written to appear in the calendar right away as not answered; those from strangers only after you answer. Changes and cancellations from the organizer update the calendar.
- **Tasks** can have a due date, a reminder and repeat. "Make a task" in a message's menu keeps a link to that message.
- **Other calendars**: the menu at the top right of the calendar imports and exports `.ics` files, for example from Google. That is a one-time copy; Mailroom does not stay in sync with an online calendar.

Reminders come as alerts on the devices you turned on under Settings, Alerts and app.

## Templates and out-of-office replies

- **Templates**: the page button at the bottom of a message inserts a saved text or saves what you wrote as a new one. `{name}` in a template becomes the first name of the person you write to. Settings, Templates lists them all.
- **Out of office**: under Settings, Out of office, set the first and last day and the text. Each sender gets the reply at most once a week. Mailing lists, newsletters, spam, other automatic mail and mail that does not name your address in To or Cc get none, so no loops can start. Replies go out when Mailroom fetches mail, so the computer it runs on has to stay on.

## Conversations and favourites

- The Inbox shows one line per conversation, at the date of its newest message. A message only joins a conversation when it answers one with the same subject. Mail you receive from your own address, such as approval requests sent in your name, always gets its own line. To see every message on its own line, turn off Settings, General, "Group mail into conversations".
- **Favourites**: search for something, then press Pin above the results. The search stays in the menu on the left, under Favourites, and always shows the current matches.

## AI assistant

Press the sparkle button at the top, or `i`, and say what you want in plain words:

- "Find the invoices from last month and label them Bills"
- "From now on, move newsletters to a folder called News"
- "Summarize this conversation", "Draft a reply that says Tuesday works"
- "Which mail from this week still needs an answer?"
- "Remind me if Ann has not answered by Friday", "Put this meeting in my calendar"

It can search, read (attachments too), move, label, star, snooze and delete mail; manage folders, labels, rules, favourites and templates; write and change drafts; and look after calendar, tasks and the out-of-office reply. When you write a message, the sparkle button at the bottom writes a text from a few words or improves yours.

**What it asks first.** It never sends by itself. A message goes out only when you press Send on the card that shows it, and only exactly as shown. It also asks before invitations and answers to them, rules, the out-of-office reply, anything that cannot be undone, and changes to more than 25 messages. Most smaller changes have an Undo. In Settings, AI assistant, you can have it ask before every change.

**Choosing a model.** Settings, AI assistant, Add a model. There are presets for Claude, OpenAI, Gemini, Mistral, DeepSeek, Groq, OpenRouter, Ollama and LM Studio, and any other service with an OpenAI-compatible address works too. The model has to support tools; the Test button checks that. You can add several and switch between them in the panel.

**Privacy.** Your question and the messages the assistant reads to answer it go to the service you choose. Nothing is sent to any service until you use the assistant. Keys are stored encrypted. Conversations are kept in memory only and are gone after a restart.

**A model on your own computer.** With [Ollama](https://ollama.com) nothing leaves your computer. It needs two settings so that the container can reach it and so that it can remember enough. Run `sudo systemctl edit ollama.service`, add the lines below, then run `sudo systemctl restart ollama`:

    [Service]
    Environment="OLLAMA_HOST=0.0.0.0:11434"
    Environment="OLLAMA_CONTEXT_LENGTH=32768"

`0.0.0.0` also opens Ollama to your network, so block port 11434 from outside in your firewall. Small models often get tools wrong, so take the largest one your computer runs well.

## Snooze, send later and reply reminders

- **Snooze** (clock button, or `b`) takes a conversation out of the Inbox until the time you pick. Then it is back on top, unread, with an alert. A reply brings it back earlier. Until then it is in the Snoozed folder.
- **Send later**: the arrow next to Send. The message waits in the Outbox, where you can still change it, cancel it or send it right away. Mailroom has to be running at that time; if it is not, the message goes out as soon as it is.
- **Reply reminders**: the same arrow offers "Remind me if nobody replies in...". For a message you already sent, open it and use its menu. If no answer has come by then, the message shows up on top of the Inbox. Automatic replies do not count as an answer.

## Alerts and the app

Settings, Alerts and app turns on notifications for the device you are using, on a PC or a phone. They arrive also when Mailroom is closed, and on a phone or in Chrome and Edge you can archive a message or mark it as read right from the notification. You choose between all mail in the Inbox and only people you have written to before. The same page installs Mailroom as an app with its own icon and can make it open the e-mail links on web pages.

Browsers only allow this on an https address with a certificate they trust. Mailroom's own certificate is not enough, even after you accept the warning. Put Mailroom behind nginx (see above) with a certificate from Let's Encrypt or another known issuer. The name has to be yours, but the server does not have to be reachable from the internet if you prove the name through DNS:

    sudo certbot certonly --manual --preferred-challenges dns -d mail.example.com

(`--manual` has to be repeated every 90 days; certbot has plugins for many DNS providers that do it for you.) On iPhone and iPad, add Mailroom to the home screen first and turn alerts on from there.

Alerts travel encrypted through the push service of the browser maker (Google, Mozilla, Apple or Microsoft), which cannot read them. The Mailroom computer needs to reach the internet for that, but nothing needs to reach it. "Sign out everywhere" also stops alerts on all devices.

## Backups

Every night Mailroom can copy all mail, attachments and settings to another folder. It is off until you turn it on:

1. In `.env`, set `MAILROOM_BACKUP` to a folder on another disk, for example `/mnt/usb/mailroom`. Create it yourself with `mkdir -p`, so that it belongs to you and not to root. Then run `docker compose up -d`.
2. In Settings, Backups, turn it on and press "Back up now" for the first copy.

Mailroom keeps the last 3 nights unless you choose otherwise. Each night takes as much space as the database file `mail.db`; attachments are stored once and only new ones are copied. If a backup fails, for example because the disk is unplugged, Mailroom shows it above the folder list, sends an alert and tries again every hour.

To bring back the newest backup, or the one of a certain day:

    docker compose down
    docker compose run --rm mailroom restore               # or: restore 2026-12-23
    docker compose up -d

This also works on a new computer, with an empty `data` folder. The mail that was there before is renamed to `mail.db.before-restore-...` and not deleted. Anything that came in after the backup is fetched again if your provider still has it.

Without Docker, choose the folder in Settings and restore with `mailroom -backup /mnt/usb/mailroom restore`, after stopping Mailroom.

## Good to know

- All mail and settings are in the `data` folder.
- Saved mail passwords are encrypted with `secret.key` in the same folder, so anyone who can copy the folder can read them. Use disk encryption if that matters.
- By default mail also stays on your provider's server.

## Run it without Docker

You need git, make, a C compiler and Go 1.21 or newer (it downloads the exact Go version the project uses by itself).

    # Ubuntu or Debian
    sudo apt install git make gcc libc6-dev golang-go
    go version    # if this is older than 1.21, install Go from https://go.dev/dl/ instead

    git clone https://github.com/madpaura/mailroom.git
    cd mailroom
    make install

The first build takes a few minutes because it compiles SQLite.

`make install` builds the program and runs `install.sh`, which copies it to `~/.local/bin`, starts it, and starts it again whenever the computer boots. If you were given `mailroom-linux-x64.tar.gz`, there is nothing to build: unpack it and run `./install.sh`.

It asks whether other computers may connect. If you say yes it asks for a password and prints the address to open. Your browser warns once about the certificate, because this computer made it itself.

If the address does not open from your PC, allow port 8420 in the Linux firewall, for example `sudo ufw allow from 192.168.0.0/16 to any port 8420 proto tcp`. Do not forward the port to the internet; use a VPN to reach it from outside.

Mail then lives in `~/.local/share/mailroom`. Update with `git pull && make install`, change the password with `~/.local/bin/mailroom passwd`, and read the log with `journalctl --user -u mailroom`. To remove it:

    systemctl --user disable --now mailroom
    rm ~/.local/bin/mailroom ~/.config/systemd/user/mailroom.service

## The desktop app

Mailroom also comes as a normal program with its own window, for people who do not want Docker or a server. It is the same Mailroom, with the mail program running behind the window. Nobody else on the computer or the network can connect to it, so it asks for no password.

**On Windows** start `mailroom-1.0.0-win-x64.exe`. It installs for the current user, needs no administrator rights, and puts Mailroom in the Start menu and on the desktop. The file is not signed, so Windows shows "Windows protected your PC": click More info, then Run anyway. To update, start the newer file. Uninstalling keeps your mail.

**On Linux** install the `.deb` on Ubuntu, Debian or Mint:

    sudo apt install ./mailroom-1.0.0-linux-amd64.deb

On other systems use the `.AppImage`: make it executable and start it. Ubuntu 24.04 and newer block AppImages like this one, so take the `.deb` there.

What is different from Mailroom in a browser:

- **PST files** are read where they are. There is no upload and no second copy.
- **Alerts** are notifications of your desktop and are on from the start.
- **Closing the window** leaves Mailroom running, because it can only fetch mail and send later while it runs. Quit it from the tray icon or with Ctrl+Q. Some desktops, such as GNOME without an extension, show no tray icon; start Mailroom again to get the window back.
- Settings, Alerts and app has starting with the computer, opening e-mail links and the **mail folder**. Settings, Backups can restore a backup.
- The spell checker downloads its dictionary from Google the first time.

Mail lives in `~/.local/share/mailroom`, on Windows in `%LOCALAPPDATA%\Mailroom`. That is also the folder of Mailroom [without Docker](#run-it-without-docker). Only one of the two can use it at a time, so stop the other one first: `systemctl --user disable --now mailroom`.

**Bring your mail from Docker**: stop it with `docker compose down`, then choose its `data` folder under Settings, Alerts and app, Mail folder. Do not run both on one folder. If they run on different computers, make a backup in one and restore it in the other.

**Build it** on Linux, with Node.js 22 or newer next to what [Build from source](#build-from-source) needs:

    make desktop            # .deb and .AppImage in desktop/dist
    make desktop-windows    # .exe; needs gcc-mingw-w64-x86-64 and wine with 32-bit support

`npm run smoke -- <program>` in `desktop` tries out a built or installed app, on Windows too.

## Build from source

`make build` makes the `mailroom` program. `make test` runs the tests; set `MAILROOM_TEST_PST=/path/file.pst` to include an import test.
