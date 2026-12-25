package main

import (
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

// Param is a {{name}} or {{name=default}} in an action. Without a default it
// must be given.
type Param struct {
	Name     string `json:"name"`
	Default  string `json:"default"`
	Required bool   `json:"required"`
}

var (
	paramRe = regexp.MustCompile(`\{\{(\w+)(?:=(.*?))?\}\}`)
	paramAt = regexp.MustCompile(`^` + paramRe.String())
	plainRe = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)
)

// {{end}} and {{else}} belong to the --format templates of docker, gh and others.
func notParam(name string) bool { return name == "end" || name == "else" }

// params lists an action's parameters in the order they first appear.
func (c Command) params() []Param {
	list := []Param{}
	for _, m := range paramRe.FindAllStringSubmatch(c.Line, -1) {
		if notParam(m[1]) {
			continue
		}
		hasDefault := strings.Contains(m[0], "=")
		i := slices.IndexFunc(list, func(p Param) bool { return p.Name == m[1] })
		if i < 0 {
			list = append(list, Param{m[1], m[2], !hasDefault})
		} else if list[i].Required && hasDefault {
			list[i].Default, list[i].Required = m[2], false
		}
	}
	return list
}

// shellContext is the quoting state at one level of command substitution.
type shellContext struct {
	quote  byte // 0, '\'' or '"'
	closer byte // ')' or '`' inside a substitution
	depth  int  // unmatched "(" inside it
}

// fill puts values in place of the parameters. A plain word goes in as it is;
// anything else travels in an environment variable and the line only names it,
// quoted for the place it lands in. A shell never reads the result of that as
// code, even if this reading of the quotes were wrong. A default was written by
// the action's author and goes in as it is.
//
// This covers one reading by a shell: eval, sh -c and ssh read their text again.
func (c Command) fill(values map[string]string) (Command, []string, error) {
	defaults := map[string]string{}
	for _, p := range c.params() {
		if _, given := values[p.Name]; !given {
			if p.Required {
				return c, nil, fmt.Errorf("%s is missing", p.Name)
			}
			defaults[p.Name] = p.Default
		}
	}
	line := c.Line
	var env []string
	var out strings.Builder
	stack := []shellContext{{}}
	// Quotes cannot be told in a here-document, and arithmetic runs what it reads.
	noPlace := strings.Contains(strings.ReplaceAll(line, "<<<", ""), "<<") || strings.Contains(line, "((")
	for i := 0; i < len(line); i++ {
		at := &stack[len(stack)-1]
		ch := line[i]
		if m := paramAt.FindStringSubmatch(line[i:]); m != nil && !notParam(m[1]) {
			text, given := values[m[1]]
			if !given {
				text = defaults[m[1]]
			} else if !plainRe.MatchString(text) {
				if noPlace {
					return c, nil, fmt.Errorf("cannot safely put this %s into a command that uses << or ((", m[1])
				}
				env = append(env, "PAI_ARG_"+m[1]+"="+text)
				text = "${PAI_ARG_" + m[1] + "}"
				switch at.quote {
				case 0:
					text = `"` + text + `"`
				case '\'':
					text = `'"` + text + `"'`
				}
			}
			out.WriteString(text)
			i += len(m[0]) - 1
			continue
		}
		out.WriteByte(ch)
		switch {
		case ch == '\\' && at.quote != '\'':
			if i+1 < len(line) {
				i++
				out.WriteByte(line[i])
			}
		case at.quote == '\'':
			if ch == '\'' {
				at.quote = 0
			}
		case ch == '$' && i+1 < len(line) && line[i+1] == '(':
			i++
			out.WriteByte('(')
			stack = append(stack, shellContext{closer: ')'})
		case ch == '`':
			if at.closer == '`' {
				stack = stack[:len(stack)-1]
			} else {
				stack = append(stack, shellContext{closer: '`'})
			}
		case at.quote == '"':
			if ch == '"' {
				at.quote = 0
			}
		case ch == '\'' || ch == '"':
			at.quote = ch
		case ch == '#' && (i == 0 || strings.IndexByte(" \t\n;(&|", line[i-1]) >= 0):
			// A comment's quotes do not count, and it needs no values.
			for i+1 < len(line) && line[i+1] != '\n' {
				i++
				out.WriteByte(line[i])
			}
		case ch == '(':
			at.depth++
		case ch == ')' && at.depth > 0:
			at.depth--
		case ch == ')' && at.closer == ')':
			stack = stack[:len(stack)-1]
		}
	}
	c.Line = out.String()
	return c, env, nil
}

// A shell reads these as part of its language, and pai must stay itself.
var shellWords = strings.Fields(`if then else elif fi for while until do done case esac in function select time end
	foreach repeat coproc nocorrect pai`)

var shellBuiltins = strings.Fields(`alias bg bind break builtin caller cd command compgen complete continue declare
	dirs disown echo enable eval exec exit export false fc fg getopts hash help history jobs kill let local logout
	mapfile popd print printf pushd pwd read readonly return set setopt shift shopt source suspend test times trap
	true type typeset ulimit umask unalias unset unsetopt wait whence where which autoload bindkey emulate rehash zle`)

// hides says what typing name in a shell would no longer reach, or "".
func hides(name string) string {
	if slices.Contains(shellWords, name) {
		return fmt.Sprintf("%s cannot be typed on its own in a shell; use: pai do %s", name, name)
	}
	if slices.Contains(shellBuiltins, name) {
		return fmt.Sprintf("with pai shell, %s hides the shell builtin of that name", name)
	}
	if path, err := exec.LookPath(name); err == nil {
		return fmt.Sprintf("with pai shell, %s hides %s", name, path)
	}
	return ""
}

// shellFunctions is code for zsh or bash that makes each action a command.
// Names are safe to print as they are: checkCommand allows no shell characters.
func shellFunctions(all map[string]Command) string {
	var b strings.Builder
	for _, n := range sortedKeys(all) {
		if commandRe.MatchString(n) && !slices.Contains(shellWords, n) {
			fmt.Fprintf(&b, "unalias %s 2>/dev/null || :\nfunction %s { command pai do %s \"$@\"; }\n", n, n, n)
		}
	}
	return b.String()
}
