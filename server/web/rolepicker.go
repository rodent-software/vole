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
	{"read", "read", "read and clone public repositories"},
	{"contribute", "contribute", "read, discuss, and push your own contrib branches"},
	{"maintain", "maintain", "push shared branches, triage, and approve on public repositories"},
	{"admin", "admin", "full admin on every repository, including private ones"},
}

var repoRoleOptions = []roleOption{
	{"none", "none", "no repository-specific entry"},
	{"read", "read", "clone, fetch, and browse"},
	{"contribute", "contribute", "discuss and push your own contrib branches"},
	{"maintain", "maintain", "push shared branches, triage, and approve"},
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
// what the entry grants in one repository. compact is for table rows, where the
// descriptions live in the radio's accessible label rather than on screen.
func newRolePicker(name, selected, legend, help, scope string, compact bool) rolePickerData {
	options := instanceRoleOptions
	if scope == "repo" {
		options = repoRoleOptions
	}
	return rolePickerData{
		Name: name, Selected: selected, Legend: legend, Help: help,
		Compact: compact, Options: options,
	}
}
