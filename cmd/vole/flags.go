package main

import (
	"errors"
	"fmt"
	"strings"
)

// The flag parser follows git's CLI conventions (gitcli(7)):
//
//   - options take `--long=value`, `--long value`, `-ovalue` or `-o value`;
//   - short options are never bundled (`-ab` is not `-a -b`);
//   - options come before arguments, and an option after an argument is an
//     error rather than something to guess about;
//   - `--` (or `--end-of-options`) ends option parsing;
//   - `-h` prints the subcommand's usage.
//
// Getting this wrong is the difference between a tool that composes and one that
// surprises people: `-title` looks like `-t -i -t -l -e` to anything that thinks
// like getopt.
type flagSpec struct {
	long    string
	short   string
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
	f := &flags{cfgPath: "vole.toml", vals: map[string][]string{}, bools: map[string]bool{}}
	byLong := map[string]flagSpec{}
	byShort := map[string]flagSpec{}
	for _, s := range specs {
		byLong[s.long] = s
		if s.short != "" {
			byShort[s.short] = s
		}
	}

	terminated := false
	seenArg := ""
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
			if seenArg != "" {
				return nil, usagef("option --%s follows argument %q; options must come before arguments", name, seenArg)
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
			name := a[1:2]
			s, ok := byShort[name]
			if !ok {
				return nil, usagef("unknown option -%s", name)
			}
			if seenArg != "" {
				return nil, usagef("option -%s follows argument %q; options must come before arguments", name, seenArg)
			}
			if s.boolean {
				if len(a) > 2 {
					return nil, usagef("option -%s takes no value", name)
				}
				f.bools[s.long] = true
				continue
			}
			val := a[2:] // the stuck form: -ovalue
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

		default:
			if seenArg == "" {
				seenArg = a
			}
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

// common specs shared by the commands that read vole.toml.
func configFlag() flagSpec { return flagSpec{long: "config", short: "c"} }
