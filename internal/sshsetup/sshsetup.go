// Package sshsetup resolves Vole's automatic SSH mode for the next boot.
//
// The packaged configuration asks for ssh_listen = "auto". On Linux a root
// helper runs before vole.service and picks the best endpoint available:
//
//  1. the system sshd on port 22, configured as Vole's front door;
//  2. Vole's own listener on port 22, when sshd is absent and 22 is free;
//  3. Vole's own listener on 2222, the conventional fallback.
//
// It writes the decision to a runtime file beside the front-door socket.
// `vole serve` reads that file when the operator's config says auto; an explicit
// ssh_listen or ssh_addr is never rewritten.
package sshsetup

import (
	"bytes"
	"strings"
)

// Result is the endpoint the helper chose.
type Result struct {
	// Listen is the concrete ssh_listen value: "socket" or "tcp".
	Listen string
	// Addr is the address clone URLs should carry.
	Addr string
	// HostKey is sshd's public host key in socket mode, empty in tcp mode.
	HostKey string
	// Detail is a one-line explanation for the journal or the terminal.
	Detail string
}

// Overlay renders the runtime file `vole serve` reads for an auto config.
// Every field is written so a previous mode's values cannot leak through a
// later one.
func (r Result) Overlay() []byte {
	var b strings.Builder
	b.WriteString("# Written by `vole ssh-setup`; do not edit. This resolves\n")
	b.WriteString("# ssh_listen = \"auto\" for the next vole serve.\n")
	b.WriteString("ssh_listen = " + quote(r.Listen) + "\n")
	b.WriteString("ssh_addr = " + quote(r.Addr) + "\n")
	b.WriteString("ssh_public_host_key_file = " + quote(r.HostKey) + "\n")
	return []byte(b.String())
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// IncludeConfigured reports whether sshd_config already includes a drop-in
// named vole.conf. sshd's Include takes effect from the line it appears on, and
// a Match block applies to everything after it, so the include must be last.
func IncludeConfigured(config []byte) bool {
	return findVoleInclude(config) != ""
}

// findVoleInclude returns the path of the first vole.conf include, or "".
func findVoleInclude(config []byte) string {
	for _, line := range strings.Split(string(config), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.EqualFold(fields[0], "Include") {
			continue
		}
		for _, arg := range fields[1:] {
			if strings.HasSuffix(arg, "/vole.conf") || arg == "vole.conf" {
				return arg
			}
		}
	}
	return ""
}

// EnsureInclude appends an Include line at the end of sshd_config unless a
// vole.conf include is already present. The existing bytes are returned
// unchanged when no edit is needed.
func EnsureInclude(config []byte, include string) ([]byte, bool) {
	if IncludeConfigured(config) {
		return config, false
	}
	var out bytes.Buffer
	out.Write(config)
	if len(config) > 0 {
		if config[len(config)-1] != '\n' {
			out.WriteByte('\n')
		}
		out.WriteByte('\n')
	}
	out.WriteString("# Vole SSH front door (installed by vole ssh-setup)\n")
	out.WriteString("Include " + include + "\n")
	return out.Bytes(), true
}
