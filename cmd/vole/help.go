package main

// The CLI's documentation lives in this file and in the group tables beside each
// command, once. Every surface is rendered from it:
//
//   - `vole help` prints the summary from the sections below;
//   - `vole <group> -h` prints that group's synopses, one line per flag, and its
//     notes;
//   - `vole help --markdown` writes docs/cli.md, which the verify workflow
//     regenerates and compares.
//
// A flag is described at the spec list that parses it, so its argument and its
// one-line meaning sit beside the code that accepts it. The subcommand table says
// which flags each subcommand takes, and checkAllowed enforces that table at
// parse time: a flag the parser accepts but no subcommand documents is refused,
// and TestFlagsDocumented walks every entry. Help, behaviour, and the reference
// therefore cannot disagree.

import (
	"fmt"
	"strings"
)

// subcommand is one verb of a command group.
type subcommand struct {
	// Name is the word after the group, with `|` between spellings that are the
	// same command (`close|reopen`). It is empty for a group that is one command,
	// such as `serve`.
	Name string
	// Synopsis is the whole command line without the leading "vole ".
	Synopsis string
	// Flags are the long option names this subcommand accepts. checkAllowed
	// refuses anything else.
	Flags []string
	// Notes are paragraphs printed after the options and in the reference.
	Notes []string
}

// group is one noun of the CLI: its subcommands, the flags they share, and the
// prose that explains them.
type group struct {
	// Name is the word after "vole ", or after the parent for a child group.
	Name string
	// Parent names the group this one is nested under, such as "admin" for
	// `vole admin account`. A top-level group leaves it empty.
	Parent string
	// Summary is one line for lists, ending without a full stop.
	Summary string
	// Banner is the group-level synopsis for a group that has child groups;
	// empty for a leaf command group, whose synopses are per subcommand.
	Banner string
	// Flags is the parse table: the same slice the command hands to parseFlags.
	Flags []flagSpec
	// Subs are the verbs this group accepts. A group with children has none.
	Subs  []subcommand
	Notes []string
	See   []seeAlso
}

type seeAlso struct{ Title, Path string }

// section is one `##` heading of the reference, and one block of `vole help`.
type section struct {
	Title  string
	Intro  []string
	Groups []*group
}

// versionGroup and helpGroup are the two commands with no group of their own.
var versionGroup = &group{
	Name:    "version",
	Summary: "print the version of the binary",
	Subs: []subcommand{{
		Synopsis: "version",
		Notes:    []string{"A package or release build prints the tag it was built from, and an\ninstallation from a module proxy prints the module version. A build from a source\ncheckout prints the commit Go recorded, with `.dirty` when the tree had\nuncommitted changes; it never claims a release version it does not carry."},
	}},
}

var helpGroup = &group{
	Name:    "help",
	Summary: "print the command summary, or one command's usage",
	Subs: []subcommand{{
		Synopsis: "help [<command>]",
		Notes:    []string{"With no argument, prints the summary `vole help` shows. With a command name,\nprints that command's usage and options, exactly as `vole <command> -h` does.", "`vole help --markdown` writes the generated CLI reference (docs/cli.md)."},
	}},
}

// cliSections is the order of both the reference and `vole help`. A group's
// children follow it in the document; see childGroups.
var cliSections = []section{
	{
		Title: "Working with the forge",
		Intro: []string{
			"`vole guide` is the page to read first, and the page to put in a repository's\n" +
				"`AGENTS.md`: the rules that hold in every repository on the instance. It is a\n" +
				"command rather than a document so that the version in hand is the version\n" +
				"described, however old the instance or the clone.",
		},
		Groups: []*group{guideGroup, passkeyGroup},
	},
	{
		Title:  "Instance",
		Groups: []*group{serveGroup},
	},
	{
		Title: "Server management",
		Intro: []string{
			"`vole admin` is the single namespace for account, repository (`repo`),\n" +
				"access (`acl`), and database (`db`) management. Without `--remote`, it changes\n" +
				"the instance named by the local `vole.toml`. With `--remote`, it sends the same\n" +
				"command over SSH and must be run by an instance admin. Database commands are\n" +
				"local-only: they read and write files on the host, not over the admin channel.\n" +
				"`--remote` accepts a Git remote name or an instance URL such as\n" +
				"`ssh://git@forge.example.com:2222`; `--json` prints the server's JSON response\n" +
				"instead of text.",
		},
		Groups: []*group{adminGroup, initGroup, serviceGroup, sshSetupGroup, accountGroup, repoGroup, aclGroup, gcGroup, indexGroup, dbGroup, whoamiGroup},
	},
	{
		Title:  "Issues",
		Groups: []*group{issueGroup},
	},
	{
		Title:  "Change requests",
		Groups: []*group{changeGroup},
	},
	{
		Title:  "Releases",
		Groups: []*group{releaseGroup},
	},
	{
		Title:  "Secrets",
		Groups: []*group{secretGroup},
	},
	{
		Title:  "Pages",
		Groups: []*group{pagesGroup},
	},
	{
		Title:  "CI",
		Groups: []*group{runnerGroup, runGroup, workflowGroup},
	},
	{
		Title:  "Internal",
		Groups: []*group{hookGroup, sshAuthorizedKeysGroup, sshExecGroup, sshShellGroup, sshConfigGroup},
	},
	{
		Title:  "Help and version",
		Groups: []*group{helpGroup, versionGroup},
	},
}

// cliRefIntro opens docs/cli.md. It is prose about the CLI as a whole, so it has
// no home in a command table and is written here.
var cliRefIntro = []string{
	"The command line is a way to use Vole, not only a way to administer it: issues,\n" +
		"comments, change requests, approvals, runs, releases, sites and secrets all have\n" +
		"commands, so a repository can be worked on entirely from a clone without the\n" +
		"browser.",
	"It is also the admin interface, deliberately: if you can run Vole on the machine,\n" +
		"you are the operator, and there is no separate admin panel to secure or keep in\n" +
		"sync.",
	"Run `vole help` for the built-in summary. If you make a usage mistake, Vole exits\n" +
		"with code `129`, just like Git.",
	"This page is generated: `vole help --markdown > docs/cli.md`. Do not edit it by\n" +
		"hand; the verify workflow fails when it differs from what the binary prints.",
}

// childGroups returns the groups nested under parent, in section order.
func childGroups(parent string) []*group {
	var out []*group
	for _, s := range cliSections {
		for _, g := range s.Groups {
			if g.Parent == parent {
				out = append(out, g)
			}
		}
	}
	return out
}

// groupPath is the command line that names the group, such as "admin account".
func groupPath(g *group) string {
	if g.Parent != "" {
		return g.Parent + " " + g.Name
	}
	return g.Name
}

// allGroups returns every group in document order.
func allGroups() []*group {
	var out []*group
	for _, s := range cliSections {
		out = append(out, s.Groups...)
	}
	return out
}

// findGroup returns the group named by its command line, such as "admin acl".
func findGroup(path string) *group {
	for _, g := range allGroups() {
		if groupPath(g) == path {
			return g
		}
	}
	return nil
}

// hasSubcommand reports whether the group documents this subcommand word, which
// is how a command tells its own "unknown subcommand" message from a flag error.
func hasSubcommand(path, name string) bool {
	g := findGroup(path)
	if g == nil {
		return false
	}
	for _, sub := range g.Subs {
		for _, spelling := range strings.Split(sub.Name, "|") {
			// A subcommand with actions of its own is documented as "protect
			// list"; the caller may only have read as far as "protect".
			if spelling == name || strings.HasPrefix(spelling, name+" ") {
				return true
			}
		}
	}
	return false
}

// documentedFlags is the option table checkAllowed enforces, keyed by the full
// command line: "vole issue new" -> the long names it accepts.
func documentedFlags(command string) (map[string]bool, bool) {
	var prefix map[string]bool
	for _, g := range allGroups() {
		base := groupPath(g)
		for _, sub := range g.Subs {
			allowed := make(map[string]bool, len(sub.Flags))
			for _, f := range sub.Flags {
				allowed[f] = true
			}
			for _, spelling := range strings.Split(sub.Name, "|") {
				name := "vole " + strings.TrimSpace(base+" "+spelling)
				switch {
				case name == command:
					return allowed, true
				case strings.HasPrefix(name, command+" "):
					// "vole admin acl protect" is documented as protect
					// list/add/…, and every action accepts the same flags.
					if prefix == nil {
						prefix = allowed
					}
				}
			}
		}
	}
	return prefix, prefix != nil
}

// groupSpecs indexes a group's parse table by long name.
func groupSpecs(g *group) map[string]flagSpec {
	m := make(map[string]flagSpec, len(g.Flags))
	for _, s := range g.Flags {
		m[s.long] = s
	}
	return m
}

// flagLabel is the option as a user types it, for help and tables.
func flagLabel(s flagSpec) string {
	label := "    --" + s.long
	if s.short != "" {
		label = "-" + s.short + ", --" + s.long
	}
	if s.arg != "" {
		label += " " + s.arg
	}
	return label
}

// usedBy lists the subcommands that accept a flag, in table order.
func usedBy(g *group, long string) []string {
	var names []string
	for _, sub := range g.Subs {
		for _, f := range sub.Flags {
			if f == long {
				names = append(names, strings.ReplaceAll(sub.Name, "|", ", "))
				break
			}
		}
	}
	return names
}

// renderHelpText is `vole <group> -h`.
func renderHelpText(g *group) string {
	var b strings.Builder

	if g.Banner != "" {
		fmt.Fprintf(&b, "usage: vole %s\n", g.Banner)
		children := childGroups(g.Name)
		if len(children) > 0 {
			b.WriteString("\n")
			for _, child := range children {
				for _, sub := range child.Subs {
					fmt.Fprintf(&b, "  %s\n", strings.TrimPrefix(sub.Synopsis, g.Name+" "))
				}
			}
		}
	} else {
		for i, sub := range g.Subs {
			lead := "usage:"
			if i > 0 {
				lead = "   or:"
			}
			fmt.Fprintf(&b, "%s vole %s\n", lead, sub.Synopsis)
		}
	}

	var flags []flagSpec
	for _, s := range g.Flags {
		if s.long == "help" {
			continue
		}
		if len(g.Subs) == 0 || len(usedBy(g, s.long)) > 0 {
			flags = append(flags, s)
		}
	}
	if len(flags) > 0 {
		width := 0
		for _, s := range flags {
			if n := len(flagLabel(s)); n > width {
				width = n
			}
		}
		b.WriteString("\nOptions:\n")
		for _, s := range flags {
			users := usedBy(g, s.long)
			desc := s.desc
			if len(g.Subs) > 1 && len(users) < len(g.Subs) && len(users) > 0 {
				desc += " (" + strings.Join(users, ", ") + ")"
			}
			fmt.Fprintf(&b, "  %-*s  %s\n", width, flagLabel(s), desc)
		}
	}

	for _, note := range g.Notes {
		b.WriteString("\n")
		b.WriteString(wrapText(note, ""))
		b.WriteString("\n")
	}
	for _, sub := range g.Subs {
		for _, note := range sub.Notes {
			b.WriteString("\n")
			if len(g.Subs) > 1 {
				b.WriteString(wrapText(note, strings.ReplaceAll(sub.Name, "|", ", ")+": "))
			} else {
				b.WriteString(wrapText(note, ""))
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// wrapText fills a note at 78 columns. A note is written as one paragraph; the
// first line may carry a prefix such as "list: ", and later lines are indented
// to match it.
func wrapText(note, prefix string) string {
	const width = 78
	indent := strings.Repeat(" ", len(prefix))
	var lines []string
	line := prefix
	started := false
	for _, w := range strings.Fields(note) {
		switch {
		case !started:
			line += w
			started = true
		case len(line)+1+len(w) <= width:
			line += " " + w
		default:
			lines = append(lines, line)
			line = indent + w
		}
	}
	return strings.Join(append(lines, line), "\n")
}

// renderUsage is `vole help`: the summary of every command.
func renderUsage() string {
	var b strings.Builder
	b.WriteString(`vole - a small software forge built on git

Git writes go over SSH, authenticated by your key. The web signs in with passkeys
and accepts issue, comment, and approval writes.

Usage:
`)
	for _, s := range cliSections {
		for _, g := range s.Groups {
			if g.Parent != "" {
				// A child is printed under its parent's banner.
				continue
			}
			if g.Banner != "" {
				fmt.Fprintf(&b, "  vole %s\n", g.Banner)
				for _, child := range childGroups(g.Name) {
					for _, sub := range child.Subs {
						fmt.Fprintf(&b, "      %s\n", strings.TrimPrefix(sub.Synopsis, g.Name+" "))
					}
				}
				continue
			}
			for _, sub := range g.Subs {
				fmt.Fprintf(&b, "  vole %s\n", sub.Synopsis)
			}
		}
	}
	b.WriteString(`
Options follow git convention: --long value, --long=value, -o value, -ovalue,
bundled short options (-am), repeated options. Options may appear before or
after arguments; -- ends option parsing.
`)
	return b.String()
}

// renderMarkdown is docs/cli.md.
func renderMarkdown() string {
	var b strings.Builder
	b.WriteString("# CLI reference\n\n")
	for _, p := range cliRefIntro {
		b.WriteString(p + "\n\n")
	}

	b.WriteString("Options follow Git's conventions: `--long value`, `--long=value`, `-o value`,\n" +
		"`-ovalue`, bundled short options such as `-am`, repeated options, and `--` to\n" +
		"end option parsing. Options may appear before or after arguments. `-h`,\n" +
		"`--help` prints any command's usage, and `vole help <command>` is the same\n" +
		"thing.\n\n")

	for _, sec := range cliSections {
		b.WriteString("## " + sec.Title + "\n\n")
		for _, p := range sec.Intro {
			b.WriteString(p + "\n\n")
		}
		var tops []*group
		for _, g := range sec.Groups {
			if g.Parent == "" {
				tops = append(tops, g)
			}
		}
		for _, g := range tops {
			children := childGroups(g.Name)
			switch {
			case len(children) > 0:
				// The section intro and the group's banner carry the heading;
				// its children get one each.
				renderMarkdownGroup(&b, g, "")
				for _, child := range children {
					renderMarkdownGroup(&b, child, "### "+groupPath(child))
				}
			case len(tops) == 1 && len(sec.Intro) == 0:
				renderMarkdownGroup(&b, g, "")
			default:
				renderMarkdownGroup(&b, g, "### "+groupPath(g))
			}
		}
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// tableCell escapes the pipe that would otherwise end a table cell, which the
// `<file|->` and `<name|url>` arguments contain.
func tableCell(s string) string {
	return strings.ReplaceAll(s, "|", "\\|")
}

func renderMarkdownGroup(b *strings.Builder, g *group, heading string) {
	if heading != "" {
		fmt.Fprintf(b, "%s\n\n", heading)
	}
	b.WriteString("```sh\n")
	if g.Banner != "" {
		fmt.Fprintf(b, "vole %s\n", g.Banner)
	}
	for _, sub := range g.Subs {
		fmt.Fprintf(b, "vole %s\n", sub.Synopsis)
	}
	b.WriteString("```\n\n")

	for _, note := range g.Notes {
		b.WriteString(note + "\n\n")
	}
	for _, sub := range g.Subs {
		for _, note := range sub.Notes {
			if sub.Name == "" {
				b.WriteString(note + "\n\n")
				continue
			}
			name := strings.ReplaceAll(sub.Name, "|", "`, `")
			fmt.Fprintf(b, "`%s` — %s\n\n", name, note)
		}
	}

	var own []flagSpec
	for _, s := range g.Flags {
		if s.long == "help" {
			continue
		}
		if len(g.Subs) > 0 && len(usedBy(g, s.long)) == 0 {
			continue
		}
		own = append(own, s)
	}
	if len(own) > 0 {
		b.WriteString("| Option | Used by | Meaning |\n|---|---|---|\n")
		for _, s := range own {
			users := usedBy(g, s.long)
			switch {
			case len(g.Subs) <= 1:
				users = []string{"—"}
			case len(users) == len(g.Subs):
				users = []string{"all"}
			}
			for i := range users {
				users[i] = strings.ReplaceAll(users[i], "|", ", ")
			}
			fmt.Fprintf(b, "| `%s` | %s | %s |\n", tableCell(strings.TrimSpace(flagLabel(s))),
				tableCell(strings.Join(users, ", ")), tableCell(s.desc))
		}
		b.WriteString("\n")
	}

	if len(g.See) > 0 {
		var links []string
		for _, s := range g.See {
			links = append(links, fmt.Sprintf("[%s](%s)", s.Title, s.Path))
		}
		b.WriteString("See " + strings.Join(links, ", ") + ".\n\n")
	}
}
