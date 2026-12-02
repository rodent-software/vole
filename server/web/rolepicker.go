package web

// The role picker: one radio control for both kinds of role Vole has. An instance
// role says what an account may do on public repositories everywhere; a
// repository role says what one entry grants in one repository. They share a
// control because they are the same decision at two scopes, and the wording is
// the only difference.

type roleOption struct {
	Value       string
	Name        string
	Description string
}

var instanceRoleOptions = []roleOption{
	{"none", "none", "no instance-wide access"},
	{"reader", "reader", "read and clone public repositories"},
	{"contributor", "contributor", "read, discuss, and push your own contrib branches"},
	{"runner", "runner", "run CI, report checks, and publish sites and artifacts on public repositories"},
	{"maintainer", "maintainer", "push shared branches, triage, and approve on public repositories"},
	{"admin", "admin", "full admin on every repository, including private ones"},
}

// botRoleOptions is the instance-role list without admin. It is derived so a
// wording change to an instance role reaches both pickers.
var botRoleOptions = withoutAdminRole(instanceRoleOptions)

func withoutAdminRole(options []roleOption) []roleOption {
	kept := make([]roleOption, 0, len(options))
	for _, opt := range options {
		if opt.Value != "admin" {
			kept = append(kept, opt)
		}
	}
	return kept
}

var repoRoleOptions = []roleOption{
	{"none", "none", "no repository-specific entry"},
	{"reader", "reader", "clone, fetch, and browse"},
	{"contributor", "contributor", "discuss and push your own contrib branches"},
	{"runner", "runner", "run jobs, report checks, and publish sites and artifacts"},
	{"maintainer", "maintainer", "push shared branches, triage, and approve"},
	{"admin", "admin", "manage access, protected branches, and settings"},
}

type rolePickerData struct {
	Name     string
	Selected string
	Legend   string
	Help     string
	Compact  bool
	Options  []roleOption
}

// newRolePicker is the one role-selection control. scope chooses the wording:
// instance roles apply to public repositories, while repository roles describe
// what the entry grants in one repository. A bot may hold an instance role but
// cannot be an instance admin, so its scope leaves that option out. compact is
// for table rows, where the descriptions live in the radio's accessible label
// rather than on screen.
func newRolePicker(name, selected, legend, help, scope string, compact bool) rolePickerData {
	options := instanceRoleOptions
	switch scope {
	case "repo":
		options = repoRoleOptions
	case "bot":
		options = botRoleOptions
	}
	return rolePickerData{
		Name: name, Selected: selected, Legend: legend, Help: help,
		Compact: compact, Options: options,
	}
}
