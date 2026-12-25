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

Add or update a variable. The value is asked for and stays hidden, so it is not in your shell history.
It can also be piped in:  pbpaste | pai set GITHUB_TOKEN

NAME is letters, digits and _. Keel's way of writing it, env:NAME, works too.

Without --dir the variable is shared: every program pai runs gets it.
With --dir it belongs to FOLDER: only programs run for that folder, or for a folder inside it, get it.
  pai set --dir . DATABASE_URL          this folder's own
  pai set --dir ~/work GITHUB_TOKEN     for everything under ~/work
Where a name is both, the nearest folder's value wins over a parent's, and any folder's over the shared one.
--dir never touches the shared variable, and without it no folder's is touched.
The folder must exist, and its path cannot have = in it.

An action gets the variables of the folder it was saved with, or of the folder it runs in when it has none.`,
	"ls": `pai ls

List the names of your variables, in every folder. Values are never shown.
A folder's variable has its folder beside it.`,
	"get": `pai get NAME

Print the value NAME has in the folder you are in: that folder's or a parent's, else the shared one.`,
	"rm": `pai rm NAME
pai rm --dir FOLDER NAME

Delete the shared variable NAME, or with --dir only the one that belongs to FOLDER.
--dir also works when the folder itself has been deleted; pai ls shows its path.`,
	"run": `pai run -- COMMAND [ARGS]

Run a command with your variables set: the shared ones, and those of the folder you are in and its parents.
  pai run -- ./deploy.sh
What your shell already has is passed on too; a variable that applies here replaces one of the same name.`,
	"export": `eval "$(pai export)"

Load your variables into the shell you are in: the shared ones, and those of this folder and its parents.
A shell keeps what it exported until it is closed. Changing folders, or changing or deleting a variable,
does not take it back, and pai does not remove what your shell already has. Use pai run for one command,
or open a new shell to start clean.`,
	"import": `pai import FILE
pai import --aliasly [FILE]

The first copies the variables of a .env file. A name you have already gets the new value.
The second copies aliases from aliasly: it shows them and asks first, and leaves aliasly's own file as it is.`,
	"backup": `pai backup FILE [--force]

Save your variables (folders' ones too) and actions in one encrypted file. It asks for a passphrase of
at least 12 characters.
Without the passphrase nobody can open the file, you included.
--force replaces a FILE that exists.`,
	"restore": `pai restore FILE

Bring variables and actions back from a backup. It shows the names it would add or change, and asks first.
Nothing you have is removed.`,
	"cmd": `pai cmd add NAME [--dir FOLDER | --anywhere] -- COMMAND
pai cmd ls
pai cmd rm NAME

Save a command under a short name. In pai ui it is a button.
It runs in the folder you are in now, in FOLDER, or with --anywhere in the folder you call it from.
{{name}} asks for a value, {{name=default}} has one. Use '...' so that your shell leaves them alone:
  pai cmd add --anywhere gc -- 'git commit -am {{message}}'
  pai do gc "fix login"
To type gc on its own, see: pai help shell`,
	"do": `pai do NAME [ARGS]

Run a saved command. ARGS fill its {{names}} in order; one you leave out is asked for.
See what there is with: pai cmd ls`,
	"shell": `eval "$(pai shell zsh)"
eval "$(pai shell bash)"

Lets you type the names of your saved commands on their own. Add the line for your shell to the end of
~/.zshrc or ~/.bashrc and open a new terminal. A command you add later needs a new terminal too.`,
	"ports": `pai ports
pai ports stop PORT [--force]

Show what is listening on this computer, and from which folder it was started; stop one.
--force is for a program that did not stop when asked.`,
	"ui": `pai ui [--port N] [--no-open]

Variables, actions and ports in the browser. It is open to this computer only, with a new link at each start.
A folder's variable shows its folder. To add one there, fill in the folder field with the folder's full path;
leave it empty for a shared variable.
Choose… beside a folder field, a variable's or an action's, picks the folder by clicking. It starts at the folder
already typed, else your home folder, with the folders pai already uses on top. Click into folders or go Up, then
Use this folder. It lists folder names only, never files, and hidden folders only when you tick Show hidden folders.
Typing a path still works.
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

// helpFor is the help a command line asks for, if it asks for any. What follows `run`, `do NAME` or `--` belongs to
// the command being run and is left alone.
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
		if a == "--" || ((name == "run" || name == "do") && i > 0) {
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
