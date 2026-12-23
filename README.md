# Mailroom

A personal mail client that runs on your Linux computer and opens in any browser.

## Set up on Linux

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

### First steps

1. Open the address the installer printed and sign in.
2. Settings, Accounts: add your address, POP3 and SMTP servers, then press Test. Gmail and Yahoo need an app password instead of your normal one. Outlook.com and Microsoft 365 will probably refuse, because Microsoft sign-in is not supported yet.
3. Settings, Import Outlook files: start with your smallest PST, and keep the originals.

### Update

    git pull && make install

Your mail and settings are kept.

### Remove

    systemctl --user disable --now mailroom
    rm ~/.local/bin/mailroom ~/.config/systemd/user/mailroom.service

This leaves your mail in `~/.local/share/mailroom`.

## Bring in your PST files

Close Outlook first. Then in Settings, Import Outlook files, either

- **upload** them from your PC's browser. Keep the tab open. If it stops, choose the same file again and it continues. The uploaded copy is deleted after a clean import; or
- **copy** them to the Linux computer yourself (USB disk, network share) and pick them there. This is the better choice for very large files.

Plan for free disk space of about twice the size of your PST files while uploading, and a little over their size afterwards. Imports survive a restart. Importing a file again adds nothing twice. Calendar entries, tasks and notes are left out.

## Search

Type words, or combine: `from:` `to:` `subject:` `filename:` `in:` `label:` `has:attachment` `is:unread` `is:starred` `before:2024-05-01` `after:` `older_than:1y` `newer_than:7d` `larger:5M` `"exact phrase"` `-without` `one OR two`.

## Good to know

- Mail lives in `~/.local/share/mailroom`. Back up that whole folder, ideally with Mailroom stopped (`systemctl --user stop mailroom`).
- Saved mail passwords are encrypted with `secret.key` in the same folder, so anyone who can copy the folder can read them. Use disk encryption if that matters.
- By default mail also stays on your provider's server.
- Forgot the password? `~/.local/bin/mailroom passwd`, then `systemctl --user restart mailroom`.
- Logs: `journalctl --user -u mailroom`.

## Build from source

`make build` makes the `mailroom` program. `make test` runs the tests; set `MAILROOM_TEST_PST=/path/file.pst` to include an import test.
