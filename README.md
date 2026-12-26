<img src="icon.svg" alt="" width="72">

# pai

**The developer's bag: everyday tools in one small binary.**

பை (pai) is Tamil for "bag". It keeps your environment variables in one file, from a terminal or a browser; it also shows and stops what is holding your ports, and runs your actions: commands you save under a name. Its page can also show small web tools you pick, if you ask for them. No dependencies, macOS and Linux.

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

## Variables for one folder

A variable is shared unless you give it a folder. A shared one reaches every program pai runs. A folder's one reaches only programs run for that folder, or for a folder inside it. If you never use `--dir`, nothing changes.

```sh
pai set --dir ~/work/shop DATABASE_URL   # the shop's own
cd ~/work/shop && pai run -- ./migrate   # gets it, and the shared ones
cd ~ && pai run -- ./migrate             # gets only the shared ones
pai ls                                   # all names; a folder's shows its folder
pai rm --dir ~/work/shop DATABASE_URL    # only that one
```

- `pai run`, `export` and `get` go by the folder you are in. An action goes by the folder it was saved with, or the one it runs in when it has none.
- Where a name is in more than one place, the nearest folder wins, then its parents, then the [profile](#profiles), then the shared one. A symlink to a folder counts as that folder.
- `set` and `rm` without `--dir` or `--profile` touch only the shared variable, and with it only that folder's. `set` needs a folder that exists and has no `=` in its path. `rm --dir` also works after the folder is deleted.
- pai adds to what your shell already has and never takes away. A variable that applies here replaces one of the same name.
- **A shell keeps what it exported until it is closed.** After `eval "$(pai export)"`, moving to another folder does not take those variables away, so what you start from that shell still gets them. Use `pai run` when that matters.
- The page (`pai ui`) shows a folder's variable with its folder, and its filter finds by name or folder. To add one there, fill in the folder field with the folder's full path (`~` is not expanded), or pick it with [Choose…](#picking-a-folder-on-the-page); leave it empty for a shared variable. The page also has [profiles](#profiles-on-the-page).

This sorts out which program is handed what. It is not a lock: anything running as you can still read the whole file.

### Picking a folder on the page

Wherever the page asks for a folder, for a variable or for an action, **Choose…** beside the field picks it by clicking. Typing a path still works.

- It starts at the folder already typed, else your home folder. The folders your variables, actions and profile ties already use are on top.
- Click a folder to go into it, or **Up** to leave it. **Use this folder** fills the field.
- A browser does not tell a page a folder's full path, so pai lists the folders itself, only for whoever has the page's link. It lists folder names, never files. It shows hidden folders only when you tick **Show hidden folders**.

## Profiles

A profile is a named set of variables and actions, such as `work`, that goes on top of the shared ones. Switch to one, or tie it to a folder. If you never make one, nothing changes.

```sh
pai profile add work
pai set --profile work API_TOKEN              # work's own; asks for the value
pai cmd add deploy --profile work --anywhere -- './deploy.sh'
pai use work                                  # switch to it, in every terminal
pai use default                               # back to the shared ones only
pai profile tie work ~/work                   # always work inside ~/work
pai profile                                   # lists them; * marks the one that applies here
pai profile untie ~/work
pai rm --profile work API_TOKEN               # only work's
pai cmd rm --profile work deploy              # only work's
pai profile rm work                           # names what will be lost, then asks
```

- A name has small letters, digits, `-` and `_`. `default` means no profile.
- **Which profile applies:** the nearest tied folder decides for everything inside it, whatever `pai use` says. A folder tied to `default` uses none. Where no folder is tied, `pai use` decides. A symlink to a folder counts as that folder.
- **Variables:** the nearest folder's wins, then the profile's, then the shared one. They go by the folder they are for, so an action saved with a folder gets that folder's profile.
- **Actions:** `do`, `show`, the search and `cmd ls` show the shared ones with the profile's on top, so a profile's action replaces a shared one of the same name. They go by the folder you call `pai` in. `cmd ls --json` adds `"profile"` to each action that comes from one.
- `set`, `rm`, `cmd add` and `cmd rm` touch a profile only with `--profile`. A variable belongs to a folder or to a profile, not both.
- `pai ls` lists every variable, a profile's with its name. When a profile applies, `ls`, `cmd ls` and `run` also write `profile: NAME` on stderr.
- `pai shell` defines the names of every profile's actions. One typed where its profile does not apply says it is not set.

### Profiles on the page

Once you have made a profile, `pai ui` shows them. With none, the page has nothing about profiles.

- The top of the page names the profile in effect for the folder `pai ui` was started in. Choosing another does what `pai use` does, in every terminal. Where a tied folder decides, the choice is closed and the page names the folder.
- The variables list has every variable, a profile's labelled with its name, and its filter finds by that name too. Show, Copy, Edit and Delete act on that one only.
- When you add a variable or an action, pick **Shared** (the default) or a profile. A variable has a folder or a profile, not both.
- The actions list has the shared ones and those of the profile in effect, each labelled. One still running stays listed after a switch, so you can stop it.
- **Creating, removing and tying profiles stays on the command line** (`pai profile`).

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

### Find one, look at it, run it

An action can say what it is for. Lists show it, and so does the page, where the action form has a field for it.

```sh
pai cmd add web --description "Start the shop's dev server" -- npm run dev
pai                              # in a terminal: your actions, to search and run
pai show web                     # print what it would run, without running it
pai cmd ls --json                # name, description, command, dir and params, for programs
```

- `pai` on its own lists your actions. Type words to narrow the list by name, description and command, or a number to run one. It asks for missing values, as `pai do` does. An empty line quits. With no actions, or outside a terminal, `pai` prints the help.
- `pai show NAME [ARGS]` prints what `pai do NAME ARGS` would give `sh`. A value that is not a plain word shows as a `PAI_ARG_…` line above the command. A `{{name}}` left as written has no value yet.
- Saving an action again keeps its description unless you give a new one. `--description ""` takes it away.

### For AI agents

`pai agent` prints a short text that tells an agent to find actions with `pai cmd ls --json`, check one with `pai show`, run it with `pai do`, and never to read your values with `pai get` or `pai export`. Put it where your agent reads its instructions:

```sh
pai agent >> AGENTS.md
```

It is an instruction, not a lock: an agent that runs as you can still read the file.

### The page, and ports

`pai ui` has actions and ports in the browser. Make an action once, then press it to run, stop it, and read its output. Find a port by its number, program or folder, then open it or stop it. Actions started from the page stop when `pai ui` stops. Whoever has the page's link can run commands as you, so don't share it.

### Parts that change

`{{name}}` is asked for when you leave it out, and `{{name=default}}` uses its default. On the page a box asks for them. A value is always treated as text, never as shell code. Commands that read their text again (`eval`, `sh -c`, `ssh`) still need care.

### Without typing `pai do`

Add this line to the end of `~/.zshrc` (for bash, `~/.bashrc` and `pai shell bash`):

```sh
eval "$(pai shell zsh)"
```

A new terminal then takes `gs` or `gc "fix the login"` on its own. pai tells you when a name would hide a command you already have.

### From aliasly

`pai import --aliasly` reads aliasly's own file, or one you name. It shows what it would add, keeps yours where a name is taken, and asks. Descriptions come too: an action you already have with the same command and folder only gets the description, if it has none. aliasly's file is never changed. Actions run in `sh`, so an alias that needs zsh or bash features may need a small change. Don't load both tools' shell lines at once: the later one wins.

## Tools on the page

The **Tools** tab of `pai ui` is optional. It shows tools of [tools.eknath.dev](https://tools.eknath.dev), a public site, inside the page. Until you press its button, pai does not go to the internet for it.

- Open the tab and press **Contact tools.eknath.dev**. It asks once each time the page is loaded.
- pai then fetches the site's two lists, `/index.json` and `/search.json`. Search by title, id or description, **Add** the ones you want as favourites, and order them with the arrows.
- **Use** shows a tool in its edit view, which is its inputs and result, loaded from tools.eknath.dev in a frame. **Back to the list** closes it.
- The frame is sandboxed and cannot move the page elsewhere. The page may frame no other site, and pai sends the tool no variable, token or message. What you type or paste into a tool is handled by that site's code.
- Favourites (id and title only) are in `tools.json` beside the env file. `pai backup` leaves them out.
- If the site cannot be reached, the tab says so. Your favourites stay listed and the other tabs work.

## The file

`~/.config/pai/env` (or `PAI_FILE`), readable only by you. Each line is `NAME=value`, `NAME@/absolute/folder=value` for a folder's variable, or `NAME@+work=value` for the profile `work`'s, and the value is everything after the first `=`, taken literally. Don't `source` this file: use `pai export` or `pai run`, which quote correctly.

Beside it, `commands.json` keeps the shared actions, and `profiles.json` the profile in use, each profile's actions and the tied folders. A version of pai without profiles ignores their variables and keeps the lines.

It is **not encrypted**. Anything running as your user can read it.

## Backup

```sh
pai backup ~/pai.backup          # variables, actions, profiles and tied folders, in one encrypted file
pai restore ~/pai.backup         # shows the names it would add or replace, then asks
```

A restore does not change which profile is in use. A backup with profiles or tied folders is marked as version 2, and a pai without profiles says a newer pai made it; without them it stays version 1. Older backups still restore.

Both ask for a passphrase, hidden. **A lost passphrase cannot be recovered**, and the backup cannot be opened without it. A restore never removes what you have. The file uses AES-256-GCM, with a key made from the passphrase by PBKDF2-SHA256 (600,000 rounds).

## License

Apache 2.0.
