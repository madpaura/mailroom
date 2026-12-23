# Mailroom

A personal mail client that runs on your Linux computer and opens in any browser.

## Set up with Docker

You need git and Docker with the compose plugin ([how to install Docker](https://docs.docker.com/engine/install/)). Everything else is built inside the container.

    git clone https://github.com/madpaura/mailroom.git
    cd mailroom
    mkdir -p data pst
    cp .env.example .env
    docker compose build
    docker compose run --rm mailroom passwd
    docker compose up -d

`passwd` asks you to choose the sign-in password. Mailroom will not start without one. Then open `https://<address of the Linux computer>:8420`; `hostname -I` shows the address. Your browser warns once about the certificate, because Mailroom made it itself.

The repository is private, so git asks you to sign in to GitHub. `gh auth login` is the easiest way. The first build takes a few minutes because it compiles SQLite.

Your mail lives in `data`, outside the container, and Mailroom reads PST files from `pst`. To keep them on another disk, change the paths in `.env` before the first start and create those folders yourself. If `id -u` does not print 1000, put your own numbers in `.env` too; otherwise Mailroom cannot write to `data`.

Docker opens port 8420 to your whole network, even if the ufw firewall is on. Do not forward the port on your router; use a VPN to reach it from outside.

### First steps

1. Open the address of your Mailroom and sign in.
2. Settings, Accounts: add your address, POP3 and SMTP servers, then press Test. Gmail and Yahoo need an app password instead of your normal one. Outlook.com and Microsoft 365 will probably refuse, because Microsoft sign-in is not supported yet.
3. Settings, Import Outlook files: start with your smallest PST, and keep the originals.

### Everyday commands

    docker compose logs -f                            # see what it is doing
    docker compose down                               # stop
    docker compose up -d                              # start; also starts by itself after a reboot
    git pull && docker compose up -d --build          # update, keeping your mail
    docker compose run --rm mailroom passwd           # change the password

## Bring in your PST files

Close Outlook first. Then in Settings, Import Outlook files, either

- **upload** them from your PC's browser. Keep the tab open. If it stops, choose the same file again and it continues. The uploaded copy is deleted after a clean import; or
- **copy** them into the `pst` folder on the Linux computer (USB disk, network share) and press "Choose on the Mailroom computer". This is the better choice for very large files.

Plan for free disk space of about twice the size of your PST files while uploading, and a little over their size afterwards. Imports survive a restart. Importing a file again adds nothing twice. Calendar entries, tasks and notes are left out.

## Search

Type words, or combine: `from:` `to:` `subject:` `filename:` `in:` `label:` `has:attachment` `is:unread` `is:starred` `before:2024-05-01` `after:` `older_than:1y` `newer_than:7d` `larger:5M` `"exact phrase"` `-without` `one OR two`.

## Good to know

- All mail and settings are in the `data` folder. To back up, run `docker compose down`, copy the whole folder, then `docker compose up -d`.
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

The repository is private, so git asks you to sign in to GitHub. `gh auth login` is the easiest way. The first build takes a few minutes because it compiles SQLite.

`make install` builds the program and runs `install.sh`, which copies it to `~/.local/bin`, starts it, and starts it again whenever the computer boots. If you were given `mailroom-linux-x64.tar.gz`, there is nothing to build: unpack it and run `./install.sh`.

It asks whether other computers may connect. If you say yes it asks for a password and prints the address to open. Your browser warns once about the certificate, because this computer made it itself.

If the address does not open from your PC, allow port 8420 in the Linux firewall, for example `sudo ufw allow from 192.168.0.0/16 to any port 8420 proto tcp`. Do not forward the port to the internet; use a VPN to reach it from outside.

Mail then lives in `~/.local/share/mailroom`. Update with `git pull && make install`, change the password with `~/.local/bin/mailroom passwd`, and read the log with `journalctl --user -u mailroom`. To remove it:

    systemctl --user disable --now mailroom
    rm ~/.local/bin/mailroom ~/.config/systemd/user/mailroom.service

## Build from source

`make build` makes the `mailroom` program. `make test` runs the tests; set `MAILROOM_TEST_PST=/path/file.pst` to include an import test.
