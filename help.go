package main

import (
	"fmt"
	"os"
	"strings"
)

// helps is what `pai help NAME` and `pai NAME --help` print.
var helps = map[string]string{
	"set": `pai set NAME
pai set --dir FOLDER NAME
pai set --profile PROFILE NAME

Add or update a variable. The value is asked for and stays hidden, so it is not in your shell history.
It can also be piped in:  pbpaste | pai set GITHUB_TOKEN

NAME is letters, digits and _. Keel's way of writing it, env:NAME, works too.

With neither --dir nor --profile the variable is shared: every program pai runs gets it.
With --profile it belongs to that profile, and only applies while the profile does (pai help profile).
With --dir it belongs to FOLDER: only programs run for that folder, or for a folder inside it, get it.
  pai set --dir . DATABASE_URL          this folder's own
  pai set --dir ~/work GITHUB_TOKEN     for everything under ~/work
Where a name is in several places, the nearest folder's value wins over a parent's, any folder's over the
profile's, and the profile's over the shared one.
--dir and --profile never touch the shared variable, and without them only the shared one is touched.
A variable cannot have both.
The folder must exist, and its path cannot have = in it.

An action gets the variables of the folder it was saved with, or of the folder it runs in when it has none.`,
	"ls": `pai ls

List the names of your variables, in every folder and profile. Values are never shown.
A folder's variable has its folder beside it, and a profile's has the profile's name.
When a profile applies here, "profile: NAME" is also written, on stderr.`,
	"get": `pai get NAME

Print the value NAME has in the folder you are in: that folder's or a parent's, else the profile's that
applies there, else the shared one.`,
	"rm": `pai rm NAME
pai rm --dir FOLDER NAME
pai rm --profile PROFILE NAME

Delete the shared variable NAME, or only the one that belongs to FOLDER or to PROFILE.
--dir also works when the folder itself has been deleted; pai ls shows its path.`,
	"run": `pai run -- COMMAND [ARGS]

Run a command with your variables set: the shared ones, those of the profile that applies here, and those of
the folder you are in and its parents.
  pai run -- ./deploy.sh
What your shell already has is passed on too; a variable that applies here replaces one of the same name.
When a profile applies, "profile: NAME" is written on stderr first.`,
	"export": `eval "$(pai export)"

Load your variables into the shell you are in: the shared ones, those of the profile that applies here, and
those of this folder and its parents.
A shell keeps what it exported until it is closed. Changing folders or profiles, or changing or deleting a
variable, does not take it back, and pai does not remove what your shell already has. Use pai run for one command,
or open a new shell to start clean.`,
	"import": `pai import FILE
pai import --aliasly [FILE]

The first copies the variables of a .env file. A name you have already gets the new value.
The second copies aliases from aliasly, with their descriptions: it shows them and asks first, and leaves aliasly's
own file as it is. An action you have already with the same command and folder only gets the description, if it
has none.`,
	"backup": `pai backup FILE [--force]

Save your variables (folders' and profiles' ones too), actions, profiles and tied folders in one encrypted
file. It asks for a passphrase of at least 12 characters.
Without the passphrase nobody can open the file, you included.
--force replaces a FILE that exists.
Which profile is in use is not saved. An older pai cannot open a backup that has profiles in it.`,
	"restore": `pai restore FILE

Bring variables, actions, profiles and tied folders back from a backup. It shows the names it would add or
change, and asks first. Nothing you have is removed, and the profile in use stays.`,
	"use": `pai use PROFILE
pai use default

Switch to a profile: its variables and actions go on top of the shared ones, in every terminal.
default goes back to the shared ones only.
A folder tied to a profile keeps that one, whatever pai use says (pai help profile).`,
	"profile": `pai profile
pai profile add PROFILE
pai profile rm PROFILE
pai profile tie PROFILE|default [FOLDER]
pai profile untie [FOLDER]

A profile is a named set of variables and actions, such as work, that goes on top of the shared ones.
pai profile lists them, marks with * the one that applies here, and shows the folders tied to each.
A PROFILE name has small letters, digits, - and _. default means no profile.
  pai profile add work
  pai set --profile work API_TOKEN
  pai cmd add deploy --profile work -- ./deploy.sh
  pai use work

tie makes FOLDER, or the one you are in, always use PROFILE, inside it too. Tied to default, it uses none.
The nearest tied folder decides; where no folder is tied, pai use does. untie ends it, also for a folder
that has been deleted.

Variables: the nearest folder's wins, then the profile's, then the shared one. They go by the folder they are
for, so an action saved with a folder gets that folder's profile.
Actions: a profile's replaces a shared one of the same name. They go by the folder you call pai in.

rm names the variables, actions and tied folders that will be lost, then asks.`,
	"cmd": `pai cmd add NAME [--dir FOLDER | --anywhere] [--description TEXT] [--profile PROFILE] -- COMMAND
pai cmd ls [--json]
pai cmd rm [--profile PROFILE] NAME

Save a command under a short name. In pai ui it is a button.
It runs in the folder you are in now, in FOLDER, or with --anywhere in the folder you call it from.
{{name}} asks for a value, {{name=default}} has one. Use '...' so that your shell leaves them alone:
  pai cmd add gc --anywhere --description "Commit everything" -- 'git commit -am {{message}}'
  pai do gc "fix login"
To type gc on its own, see: pai help shell

--description says what it is for; lists and the search show it. Saving the action again keeps it unless you
give a new one, and --description "" takes it away. Options go after NAME and before --.
ls --json prints each action's name, description, command, dir and params, for programs to read.
--profile saves it in that profile, or removes it from there; without it only the shared actions are touched.
ls lists the shared actions with those of the profile that applies here on top, and --json names the profile
of each one that comes from it.
pai alone, in a terminal, searches the actions: type words to narrow the list, a number to run one,
or press Enter on an empty line to quit.`,
	"do": `pai do NAME [ARGS]

Run a saved command. ARGS fill its {{names}} in order; one you leave out is asked for.
Where a profile applies, its action of that name is the one run.
See what there is with: pai cmd ls
To search them instead, type pai on its own. To see one before running it: pai show NAME`,
	"show": `pai show NAME [ARGS]

Print what pai do NAME ARGS would give sh, and run nothing.
  pai show gc "fix login"
A value that is not a plain word is passed in a variable, so it is printed first, as PAI_ARG_name='...'.
Words beyond the {{names}} are printed as set -- '...'. A {{name}} left as written has no value yet.
The folder it runs in and your variables are not printed.`,
	"agent": `pai agent

Print a short text that tells an AI agent how to find, check and run your actions without reading your values.
Put it where your agent reads its instructions:  pai agent >> AGENTS.md`,
	"shell": `eval "$(pai shell zsh)"
eval "$(pai shell bash)"

Lets you type the names of your saved commands on their own. Add the line for your shell to the end of
~/.zshrc or ~/.bashrc and open a new terminal. A command you add later needs a new terminal too.
Every profile's names are included; which command a name runs is decided when you type it.`,
	"ports": `pai ports
pai ports stop PORT [--force]

Show what is listening on this computer, and from which folder it was started; stop one.
--force is for a program that did not stop when asked.`,
	"ui": `pai ui [--port N] [--no-open]

Variables, actions, ports and tools in the browser. It is open to this computer only, with a new link at each start.
A folder's variable shows its folder. To add one there, fill in the folder field with the folder's full path;
leave it empty for a shared variable.
Once you have a profile (pai help profile), the top of the page names the one in effect for the folder pai ui
was started in, and choosing another there does what pai use does. Where a tied folder decides, the choice is
closed and the page names the folder. Every variable is listed with its profile. The actions are the shared ones,
those of the profile in effect, and any still running. When you add either one, pick shared or a profile; a
variable has a folder or a profile, not both. Creating, removing and tying profiles stays on the command line:
pai profile.
Choose… beside a folder field, a variable's or an action's, picks the folder by clicking. It starts at the folder
already typed, else your home folder, with the folders pai already uses on top. Click into folders or go Up, then
Use this folder. It lists folder names only, never files, and hidden folders only when you tick Show hidden folders.
Typing a path still works.
The Tools tab is optional. It shows tools of https://tools.eknath.dev inside the page: search them, keep favourites
in order, and use each in its edit view. Nothing is fetched from the internet until you open the tab and press
Contact tools.eknath.dev. pai then reads the site's list of tools, and a tool you use is loaded from that site in a
closed-off frame. pai sends it no variable, token or message. Favourites are kept in tools.json beside your file
(pai path); pai backup leaves them out.
--port N    another port (default 4724; 0 takes any free one)
--no-open   only print the link

On a server (a VPS) the link does not open by itself, because the page is not on the internet:
  1. On the server:         pai ui --no-open
  2. On your own computer:  ssh -L 4724:127.0.0.1:4724 you@your-server
     Leave that terminal open.
  3. Open the link that step 1 printed, in the browser of your own computer.
Everything also works without the page: pai help`,
	"path":    "pai path\n\nPrint where your variables are kept. Set PAI_FILE to use another file.",
	"version": "pai version\n\nPrint which build this is.",
}

// helpFor is the help a command line asks for, if it asks for any. What follows `run`, `do NAME`, `show NAME` or `--`
// belongs to the command being run and is left alone.
func helpFor(args []string) (string, bool) {
	if len(args) == 0 {
		return usage, true
	}
	name := args[0]
	if name == "help" || name == "-h" || name == "--help" {
		if len(args) == 1 {
			return usage, true
		}
		if text, ok := helps[args[1]]; ok {
			return text + "\n", true
		}
		return fmt.Sprintf("There is no command %q.\n\n%s", args[1], usage), true
	}
	text, known := helps[name]
	if !known {
		return "", false
	}
	for i, a := range args[1:] {
		if a == "--" || ((name == "run" || name == "do" || name == "show") && i > 0) {
			return "", false
		}
		if a == "--help" || a == "-h" {
			return text + "\n", true
		}
	}
	return "", false
}

// overSSH says how to open a page of this machine on the computer the person sits at, or "" when that is this one.
func overSSH(port int) string {
	at := strings.Fields(os.Getenv("SSH_CONNECTION")) // client address, its port, this address, its port
	if len(at) != 4 {
		return ""
	}
	user, door := os.Getenv("USER"), ""
	if user == "" {
		user = "you"
	}
	if at[3] != "22" {
		door = "-p " + at[3] + " "
	}
	return fmt.Sprintf(`You are on a server, so the link does not open from here. On your own computer:
  1. In a new terminal, and leave it open:
     ssh %s-L %d:127.0.0.1:%d %s@%s
     (or with the name you always use for this server)
  2. Open the link above in your browser.
`, door, port, port, user, at[2])
}
