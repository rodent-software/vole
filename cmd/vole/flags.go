package main

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// The flag parser follows git's CLI conventions (gitcli(7)):
//
//   - options take `--long=value`, `--long value`, `-ovalue` or `-o value`;
//   - short options may be bundled, as in `git commit -am msg`, but the first
//     option that takes a value consumes the rest of the cluster;
//   - options may appear before or after arguments, as in git itself;
//   - `--` (or `--end-of-options`) ends option parsing;
//   - `-h` prints the subcommand's usage.
//
// Getting this wrong is the difference between a tool that composes and one that
// surprises people: `-title` looks like `-t -i -t -l -e` to anything that thinks
// like getopt.
type flagSpec struct {
	long  string
	short string
	// arg names the value in help and in the reference, such as "<path>". A
	// boolean flag has no argument and takes no value.
	arg string
	// desc is the one line shown beside the flag in `vole <group> -h` and in
	// the generated reference. A flag without one fails TestFlagsDocumented.
	desc    string
	boolean bool
}

type flags struct {
	cfgPath string
	vals    map[string][]string
	bools   map[string]bool
	rest    []string
	help    bool
}

// usageErr marks an error as a command-line mistake, which exits 129 like git.
type usageErr struct{ msg string }

func (e usageErr) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return usageErr{msg: fmt.Sprintf(format, args...)}
}

func isUsageErr(err error) bool {
	var u usageErr
	return errors.As(err, &u)
}

func parseFlags(args []string, specs ...flagSpec) (*flags, error) {
	f := &flags{cfgPath: "", vals: map[string][]string{}, bools: map[string]bool{}}
	byLong := map[string]flagSpec{}
	byShort := map[string]flagSpec{}
	for _, s := range specs {
		byLong[s.long] = s
		if s.short != "" {
			byShort[s.short] = s
		}
	}

	// Options may appear before or after arguments, as in git itself: `git commit
	// -m msg path` is valid, so refusing `vole issue comment <id> -m msg` would be
	// a local dialect rather than git's. A positional that begins with "-" needs a
	// preceding `--`, which is also git's rule.
	terminated := false
	for i := 0; i < len(args); i++ {
		a := args[i]

		if terminated {
			f.rest = append(f.rest, a)
			continue
		}
		if a == "--" || a == "--end-of-options" {
			terminated = true
			continue
		}
		if a == "-h" || a == "--help" {
			f.help = true
			continue
		}

		switch {
		case strings.HasPrefix(a, "--"):
			name, val, hasVal := strings.Cut(a[2:], "=")
			s, ok := byLong[name]
			if !ok {
				return nil, usagef("unknown option --%s", name)
			}
			if s.boolean {
				if hasVal {
					return nil, usagef("option --%s takes no value", name)
				}
				f.bools[s.long] = true
				continue
			}
			if !hasVal {
				if i+1 >= len(args) {
					return nil, usagef("option --%s requires a value", name)
				}
				i++
				val = args[i]
			}
			f.vals[s.long] = append(f.vals[s.long], val)

		case strings.HasPrefix(a, "-") && len(a) > 1:
			// A short cluster is read left to right. A boolean keeps the
			// cluster going; a value option takes the rest of the cluster, or
			// the next argument when there is no rest. That is how
			// `git commit -am msg` means `-a -m msg` while `-mm` means
			// `-m m`.
			for j := 1; j < len(a); j++ {
				name := a[j : j+1]
				if name == "h" {
					f.help = true
					continue
				}
				s, ok := byShort[name]
				if !ok {
					return nil, usagef("unknown option -%s", name)
				}
				if s.boolean {
					if j+1 < len(a) && a[j+1] == '=' {
						return nil, usagef("option -%s takes no value", name)
					}
					f.bools[s.long] = true
					continue
				}
				val := a[j+1:] // the stuck form: -ovalue
				if strings.HasPrefix(val, "=") {
					// `-o=value` is the long-option habit. Accepting it silently
					// would make the value "=value", so say what to write instead.
					return nil, usagef("option -%s takes its value attached (-%sv) or use --long=v", name, name)
				}
				if val == "" {
					if i+1 >= len(args) {
						return nil, usagef("option -%s requires a value", name)
					}
					i++
					val = args[i]
				}
				f.vals[s.long] = append(f.vals[s.long], val)
				break
			}

		default:
			f.rest = append(f.rest, a)
		}
	}
	if v := f.one("config"); v != "" {
		f.cfgPath = v
	}
	return f, nil
}

// one returns the last value given for a flag.
func (f *flags) one(name string) string {
	v := f.vals[name]
	if len(v) == 0 {
		return ""
	}
	return v[len(v)-1]
}

// all returns every value, for repeatable flags like -l.
func (f *flags) all(name string) []string { return f.vals[name] }

func (f *flags) has(name string) bool { return f.bools[name] }

// given reports whether a value flag appeared at all, which is how a command
// distinguishes "leave this field alone" from "set it to nothing".
func (f *flags) given(name string) bool { _, ok := f.vals[name]; return ok }

// checkAllowed rejects options that the chosen subcommand does not take. Git
// gives each subcommand its own option table; sharing one table across a group
// would make `vole issue close --title x` look accepted while doing nothing.
//
// The table is the help table, not a second list beside it: a flag the parser
// accepts but the documentation does not name is a refusal here, so the two
// cannot drift apart.
func (f *flags) checkAllowed(command string) error {
	allowed, ok := documentedFlags(command)
	if !ok {
		return fmt.Errorf("no help entry for %q: every command that accepts flags needs one", command)
	}
	var extra []string
	for name := range f.vals {
		if !allowed[name] {
			extra = append(extra, name)
		}
	}
	for name := range f.bools {
		if !allowed[name] {
			extra = append(extra, name)
		}
	}
	if len(extra) == 0 {
		return nil
	}
	sort.Strings(extra)
	return usagef("option --%s is not valid for %s", extra[0], command)
}

// common specs shared by the commands that read vole.toml.
func configFlag() flagSpec {
	return flagSpec{
		long:  "config",
		short: "c",
		arg:   "<path>",
		desc:  "the vole.toml to read; default is ./vole.toml, then ~/.vole/vole.toml",
	}
}
