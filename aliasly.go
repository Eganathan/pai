package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type aliaslyParam struct {
	name, def     string
	required, raw bool
}

type aliaslyAlias struct {
	name, command, description string
	params                     []aliaslyParam
}

func aliaslyPath() (string, error) {
	if dir := os.Getenv("ALIASLY_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "config.yaml"), nil
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "aliasly", "config.yaml"), nil
}

// yamlReader reads the part of YAML that aliasly writes: maps, lists, plain and
// quoted text on one line, and "|" blocks. Anything else is refused with its line
// number, never guessed at.
type yamlReader struct {
	lines []string
	at    int
}

var yamlKey = regexp.MustCompile(`^([A-Za-z0-9_-]+):(?: +(.*))?$`)

func (y *yamlReader) fail(what string) error {
	return fmt.Errorf("line %d: %s", y.at+1, what)
}

// peek skips blank lines and comments; indent is -1 at the end.
func (y *yamlReader) peek() (indent int, text string) {
	for ; y.at < len(y.lines); y.at++ {
		text = strings.TrimLeft(y.lines[y.at], " ")
		if text != "" && text[0] != '#' && y.lines[y.at] != "---" {
			return len(y.lines[y.at]) - len(text), strings.TrimRight(text, " ")
		}
	}
	return -1, ""
}

func isItem(text string) bool { return text == "-" || strings.HasPrefix(text, "- ") }

func (y *yamlReader) node(indent int) (any, error) {
	if _, text := y.peek(); isItem(text) {
		return y.list(indent)
	}
	m := map[string]any{}
	for {
		in, text := y.peek()
		if in < indent || (in == indent && isItem(text)) {
			return m, nil
		}
		k := yamlKey.FindStringSubmatch(text)
		if in > indent || k == nil {
			return nil, y.fail("pai cannot read this form of YAML")
		}
		if _, twice := m[k[1]]; twice {
			return nil, y.fail(k[1] + " is there twice")
		}
		var v any
		var err error
		rest := strings.TrimSpace(k[2])
		switch {
		case strings.HasPrefix(rest, "|"):
			v, err = y.block(indent, rest)
		case rest == "" || rest[0] == '#':
			y.at++
			v = ""
			if in, text := y.peek(); in > indent || (in == indent && isItem(text)) {
				v, err = y.node(in)
			}
		default:
			if v, err = yamlText(rest); err != nil {
				err = y.fail(err.Error())
			}
			y.at++
		}
		if err != nil {
			return nil, err
		}
		m[k[1]] = v
	}
}

func (y *yamlReader) list(indent int) (any, error) {
	list := []any{}
	for {
		in, text := y.peek()
		if in < indent || !isItem(text) {
			return list, nil
		}
		// The dash counts as indentation of what follows it.
		y.lines[y.at] = strings.Replace(y.lines[y.at], "-", " ", 1)
		inner, _ := y.peek()
		if in > indent || inner <= indent {
			return nil, y.fail("pai cannot read this form of YAML")
		}
		v, err := y.node(inner)
		if err != nil {
			return nil, err
		}
		list = append(list, v)
	}
}

// block reads literal text: "|" ends in one line break, "|-" in none.
func (y *yamlReader) block(indent int, head string) (string, error) {
	if head != "|" && head != "|-" && head != "|+" {
		return "", y.fail("pai cannot read this form of YAML")
	}
	var out []string
	inner := -1
	for y.at++; y.at < len(y.lines); y.at++ {
		l := y.lines[y.at]
		in := len(l) - len(strings.TrimLeft(l, " "))
		if in == len(l) && (inner < 0 || in < inner) {
			out = append(out, "")
			continue
		}
		if inner < 0 {
			inner = in
		}
		if in < inner || inner <= indent {
			break
		}
		out = append(out, l[inner:])
	}
	// How it ends makes no difference to a command.
	return strings.TrimRight(strings.Join(out, "\n"), "\n"), nil
}

func yamlText(s string) (string, error) {
	bad := errors.New("pai cannot read this form of YAML")
	end := 0
	switch s[0] {
	case '\'':
		for end = 1; end < len(s); end++ {
			if s[end] == '\'' {
				if end+1 < len(s) && s[end+1] == '\'' {
					end++
					continue
				}
				break
			}
		}
	case '"':
		for end = 1; end < len(s) && s[end] != '"'; end++ {
			if s[end] == '\\' {
				end++
			}
		}
	default:
		if strings.ContainsRune("&*!|>%@`{[", rune(s[0])) && s != "[]" {
			return "", bad
		}
		if i := strings.Index(s, " #"); i >= 0 {
			s = strings.TrimSpace(s[:i])
		}
		if strings.Contains(s, ": ") || strings.HasSuffix(s, ":") {
			return "", bad
		}
		if s == "~" || s == "null" || s == "[]" {
			s = ""
		}
		return s, nil
	}
	if end >= len(s) {
		return "", bad
	}
	if rest := strings.TrimSpace(s[end+1:]); rest != "" && rest[0] != '#' {
		return "", bad
	}
	if s[0] == '\'' {
		return strings.ReplaceAll(s[1:end], "''", "'"), nil
	}
	text, err := strconv.Unquote(s[:end+1])
	if err != nil {
		return "", bad
	}
	return text, nil
}

func readAliasly(text string) ([]aliaslyAlias, error) {
	y := &yamlReader{lines: strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")}
	in, _ := y.peek()
	root, err := y.node(max(in, 0))
	if err != nil {
		return nil, err
	}
	top, _ := root.(map[string]any)
	items, ok := top["aliases"].([]any)
	if !ok {
		return nil, errors.New("there are no aliases in it")
	}
	str := func(v any) string { s, _ := v.(string); return s }
	var list []aliaslyAlias
	for _, it := range items {
		m, _ := it.(map[string]any)
		a := aliaslyAlias{name: str(m["name"]), command: str(m["command"]), description: str(m["description"])}
		params, _ := m["params"].([]any)
		for _, p := range params {
			m, _ := p.(map[string]any)
			a.params = append(a.params, aliaslyParam{str(m["name"]), str(m["default"]), str(m["required"]) == "true", str(m["raw"]) == "true"})
		}
		list = append(list, a)
	}
	return list, nil
}

// action turns an alias into an action, or says why it cannot be the same.
func (a aliaslyAlias) action() (Command, error) {
	c := Command{Line: strings.TrimSpace(a.command), Description: oneLine(a.description)}
	if err := checkCommand(a.name, c); err != nil {
		return c, err
	}
	var order, wanted []string
	for _, p := range c.params() {
		order = append(order, p.Name)
	}
	for _, p := range a.params {
		wanted = append(wanted, p.name)
		if p.raw {
			return c, fmt.Errorf("%s: %s is a raw parameter, which pai does not have", a.name, p.name)
		}
		if strings.ContainsAny(p.def, "}\n") {
			return c, fmt.Errorf("%s: the default of %s cannot be written as {{%s=...}}", a.name, p.name, p.name)
		}
		if !p.required {
			c.Line = strings.ReplaceAll(c.Line, "{{"+p.name+"}}", "{{"+p.name+"="+p.def+"}}")
		}
	}
	if !slices.Equal(order, wanted) {
		return c, fmt.Errorf("%s: its parameters differ from the {{names}} in its command, or come in another order", a.name)
	}
	return c, nil
}

func importAliasly(s Store, args []string) error {
	if len(args) > 1 {
		return errors.New("usage: pai import --aliasly [FILE]")
	}
	path, err := aliaslyPath()
	if len(args) == 1 {
		path, err = args[0], nil
	}
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	list, err := readAliasly(string(data))
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	have, err := s.Commands()
	if err != nil {
		return err
	}
	add := map[string]Command{}
	describe := map[string]Command{} // already here, without the description aliasly has
	var clashes, left, notes []string
	same := 0
	for _, a := range list {
		c, err := a.action()
		old, taken := have[a.name]
		switch {
		case err != nil:
			left = append(left, err.Error())
		case taken && old.Line == c.Line && old.Dir == c.Dir:
			same++
			if old.Description == "" && c.Description != "" {
				describe[a.name] = c
			}
		case taken:
			clashes = append(clashes, a.name)
		default:
			add[a.name] = c
			if w := hides(a.name); w != "" {
				notes = append(notes, w)
			}
		}
	}
	show := func(title string, lines []string) {
		if len(lines) > 0 {
			fmt.Fprintf(os.Stderr, "%s\n  %s\n", title, strings.Join(lines, "\n  "))
		}
	}
	var adding []string
	for _, n := range sortedKeys(add) {
		line := n + "  " + strings.ReplaceAll(add[n].Line, "\n", "\n    ")
		if add[n].Description != "" {
			line += "  # " + add[n].Description
		}
		adding = append(adding, line)
	}
	var describing []string
	for _, n := range sortedKeys(describe) {
		describing = append(describing, n+"  "+describe[n].Description)
	}
	show("Will add:", adding)
	show("Will give a description to:", describing)
	show("Already in pai with another command, so yours stays:", clashes)
	show("Left out:", left)
	show("Note:", notes)
	if same > 0 {
		fmt.Fprintf(os.Stderr, "%d already here\n", same)
	}
	var doing []string
	if len(add) > 0 {
		doing = append(doing, fmt.Sprintf("add these %d", len(add)))
	}
	if len(describe) > 0 {
		doing = append(doing, fmt.Sprintf("describe these %d", len(describe)))
	}
	if len(doing) == 0 {
		fmt.Fprintln(os.Stderr, "nothing to add")
		return nil
	}
	question := strings.Join(doing, " and ")
	question = strings.ToUpper(question[:1]) + question[1:]
	if !confirm(question + "? aliasly's file is not changed.") {
		return errors.New("nothing added")
	}
	// Under the lock, so a description written while the question waited stays.
	err = s.editCommands(func(all map[string]Command) error {
		maps.Copy(all, add)
		for n, c := range describe {
			if now, ok := all[n]; ok && now.Line == c.Line && now.Dir == c.Dir && now.Description == "" {
				all[n] = c
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(add) > 0 {
		fmt.Fprintf(os.Stderr, "added %d\n", len(add))
	}
	if len(describe) > 0 {
		fmt.Fprintf(os.Stderr, "described %d\n", len(describe))
	}
	return nil
}
