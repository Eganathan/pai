<img src="icon.svg" alt="" width="72">

# pai

**The developer's bag: everyday tools in one small binary.**

பை (pai) is Tamil for "bag". It keeps your environment variables in one file, from a terminal or a browser; it also shows and stops what is holding your ports, and runs your actions: commands you save under a name. No dependencies, macOS and Linux.

## Install

macOS or Linux, one line:

```sh
curl -fsSL https://raw.githubusercontent.com/Eganathan/pai/main/scripts/install.sh | bash
```

From source:

```sh
go build -o ~/.local/bin/pai .   # ~/.local/bin must be on your PATH
pai set TELEGRAM_TOKEN           # asks for the value, hidden
pai ls                           # names only
pai run -- ./deploy.sh           # the command gets the variables
eval "$(pai export)"             # or load them into this shell
pai import .env                  # copy in an existing file
pai ui                           # edit in the browser
```

Keel writes a variable's place as `env:NAME`. pai takes that too: `pai set env:TELEGRAM_TOKEN` saves `TELEGRAM_TOKEN`.

On a server the page is not on the internet, so its link needs one more step: `pai ui` prints the `ssh` line to run on your own computer first. Everything also works without the page, and `pai help NAME` explains each command.

## Actions and ports

An action is a command or script saved under a name. On the page it is a button.

```sh
pai cmd add web -- npm run dev   # saved with this folder
pai do web                       # run it from anywhere
pai cmd add gs --anywhere -- git status          # runs in the folder you are in
pai cmd add gc --anywhere -- 'git commit -am {{message}}'   # asks for the message
pai do gc "fix the login"        # or give it
pai cmd add ship -- $'go test ./...\ngo build'   # steps, one per line
pai ports                        # what is listening, and from which folder
pai ports stop 3000              # says so if it did not go; then add --force
```

`pai ui` does the same. Make an action once, then press it to run, stop it, and read its output. Find a port by its number, program or folder, then open it or stop it. Actions started from the page stop when `pai ui` stops. Whoever has the page's link can run commands as you, so don't share it.

### Parts that change

`{{name}}` is asked for when you leave it out, and `{{name=default}}` uses its default. On the page a box asks for them. A value is always treated as text, never as shell code. Commands that read their text again (`eval`, `sh -c`, `ssh`) still need care.

### Without typing `pai do`

Add this line to the end of `~/.zshrc` (for bash, `~/.bashrc` and `pai shell bash`):

```sh
eval "$(pai shell zsh)"
```

A new terminal then takes `gs` or `gc "fix the login"` on its own. pai tells you when a name would hide a command you already have.

### From aliasly

`pai import --aliasly` reads aliasly's own file, or one you name. It shows what it would add, keeps yours where a name is taken, and asks. aliasly's file is never changed. Actions run in `sh`, so an alias that needs zsh or bash features may need a small change. Don't load both tools' shell lines at once: the later one wins.

## The file

`~/.config/pai/env` (or `PAI_FILE`), readable only by you. Each line is `NAME=value`, and the value is everything after the first `=`, taken literally. Don't `source` this file: use `pai export` or `pai run`, which quote correctly.

It is **not encrypted**. Anything running as your user can read it.

## Backup

```sh
pai backup ~/pai.backup          # variables and actions, in one encrypted file
pai restore ~/pai.backup         # shows the names it would add or replace, then asks
```

Both ask for a passphrase, hidden. **A lost passphrase cannot be recovered**, and the backup cannot be opened without it. A restore never removes what you have. The file uses AES-256-GCM, with a key made from the passphrase by PBKDF2-SHA256 (600,000 rounds).

## License

Apache 2.0.
