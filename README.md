# pai

**The developer's bag: everyday tools in one small binary.**

பை (pai) is Tamil for "bag". Today it keeps your environment variables in one file, from a terminal or a browser; ports, commands and scripts come later. No dependencies, macOS and Linux.

## Install

From a release, once one is published:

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

On a server, run `pai ui --no-open` there, forward the port with `ssh -L 4724:127.0.0.1:4724 user@server`, and open the printed link.

## The file

`~/.config/pai/env` (or `PAI_FILE`), readable only by you. Each line is `NAME=value`, and the value is everything after the first `=`, taken literally. Don't `source` this file: use `pai export` or `pai run`, which quote correctly.

It is **not encrypted**. Anything running as your user can read it.

## License

Apache 2.0.
