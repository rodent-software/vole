package config

// Validation of the configuration the server is about to run with.
//
// The settings in this file are not independent: a development login behind a
// public URL, an HTTPS listener with no name to certify, a self-registration
// form on an origin WebAuthn will not accept. Each of those used to be a warning
// at best, and a warning an operator never reads is not a control. Validate is
// the reason `vole serve` refuses to start instead.
//
// It is deliberately strict about shape and permissive about values: a hostname
// may be anything DNS allows, but it may not be a URL, and a size may be any
// non-negative number, but not a negative one.

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"rodent.software/vole/forge/access"
)

// accountNameRE is the roster's account-name rule. It is duplicated here rather
// than imported because config is the leaf package the rest of the instance
// builds on; TestAccountNameRuleMatchesRoster keeps the two in step.
var accountNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,31}$`)

// dnsNameRE is a host name without a trailing dot: one or more labels, each
// starting and ending alphanumeric.
var dnsNameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// unixAccountRE is the shape of an operating-system account name, which is what
// ssh_user names. It is not the roster's rule: a Unix name may start with an
// underscore and may be a single character.
var unixAccountRE = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// emailRE is not RFC 5322. It is a check that the value is a single address and
// not a list, a display name, or a line of something else that reached the file.
var emailRE = regexp.MustCompile(`^[^@\s,;<>"]+@[^@\s,;<>"]+\.[^@\s,;<>"]+$`)

// Validate reports every reason this configuration must not start. It returns an
// error that names all of them at once, because an operator fixing a config file
// should not have to restart the service to find the next problem.
func (c *Config) Validate() error {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}

	// Listeners.
	httpHost, _, httpErr := splitAddr("http_addr", c.HTTPAddr)
	if httpErr != nil {
		add("%v", httpErr)
	}
	if _, _, err := splitAddr("ssh_addr", c.SSHAddr); err != nil {
		add("%v", err)
	}
	// The forced command runs with sshd's working directory, which is not the
	// instance's: a relative socket path would point somewhere nobody meant.
	if socket := strings.TrimSpace(c.SSHSocket); socket != "" && !filepath.IsAbs(socket) {
		add("ssh_socket must be an absolute path, got %q", socket)
	}

	// One switch decides how SSH is served, and each mode owns its requirements.
	// "socket" means sshd authenticates and this process is reached over a local
	// socket, so it needs the account sshd runs, the key a job will verify, and a
	// clone URL with no port.
	switch c.SSHListen {
	case SSHListenTCP, SSHListenSocket, SSHListenNone, SSHListenAuto:
	case "":
		add(`ssh_listen must be "tcp", "socket", "auto", or "none", got an empty value`)
	default:
		add(`ssh_listen must be "tcp", "socket", "auto", or "none", got %q`, c.SSHListen)
	}
	if c.SSHUser == "vole" {
		add("ssh_user cannot be %q: that is the service account, and the front door must not run as it", c.SSHUser)
	}
	if user := strings.TrimSpace(c.SSHUser); user != "" && !unixAccountRE.MatchString(user) {
		add("ssh_user must be a plain account name such as %q, got %q", "git", c.SSHUser)
	}
	if keyFile := strings.TrimSpace(c.SSHPublicHostKeyFile); keyFile != "" && !filepath.IsAbs(keyFile) {
		add("ssh_public_host_key_file must be an absolute path, got %q", keyFile)
	}
	if c.SSHListen == SSHListenSocket {
		if strings.TrimSpace(c.SSHUser) == "" {
			add(`ssh_listen = "socket" needs ssh_user: it is the account sshd runs the forced command as`)
		}
		if strings.TrimSpace(c.SSHPublicHostKeyFile) == "" {
			add(`ssh_listen = "socket" needs ssh_public_host_key_file: sshd presents the key a job verifies, not this process`)
		}
		if _, port, err := splitAddr("ssh_addr", c.SSHAddr); err == nil && port != 22 {
			add(`ssh_listen = "socket" serves sshd on port 22, so ssh_addr must not put another port in clone URLs, got %q`, c.SSHAddr)
		}
	}
	if strings.TrimSpace(c.HTTPSAddr) != "" {
		if _, _, err := splitAddr("https_addr", c.HTTPSAddr); err != nil {
			add("%v", err)
		}
	}

	// The public URL is an origin, not a link: WebAuthn binds credentials to it,
	// and every generated link is built by appending a path to it.
	public, err := ParsePublicURL(c.PublicURL)
	if err != nil {
		add("%v", err)
	}
	if c.PagesDomain != "" && !validDNSSuffix(c.PagesDomain) {
		add("pages_domain must be a bare DNS suffix such as %q (lowercase labels, no scheme, port or path), got %q",
			"example.com", c.PagesDomain)
	}
	if c.PagesRef != "" && !validRefName(c.PagesRef) {
		add("pages_ref must be a branch name, got %q", c.PagesRef)
	}
	// The artifacts branch is Paca's image store, not a site. Serving it as a site
	// would expose the raw index and manifests, and would make a store push a deploy.
	// The name is core/images.Branch; it is repeated here because config is a leaf
	// package and this is the one place the two must agree.
	if strings.TrimSpace(c.PagesRef) == "paca" {
		add("pages_ref cannot be the Paca artifacts branch (paca): a site is served from a source branch")
	}

	// Development login is the one switch that hands out a session without a
	// credential. Three things have to agree before it is allowed: the operator
	// said the instance is a development instance, nothing public is configured,
	// and the listener could not be reached from anywhere but the machine.
	if name := strings.TrimSpace(c.DevLogin); name != "" {
		switch {
		case !c.DevOnly:
			add("dev_login requires dev_only = true: development login signs a browser in without a credential and must never be reachable from a public instance")
		case !accountNameRE.MatchString(name):
			add("dev_login must name an account (lowercase letters, digits, dash, underscore), got %q", name)
		case strings.TrimSpace(c.HTTPSAddr) != "":
			add("dev_login cannot be combined with https_addr: that listener is reachable from the network")
		case public != nil && !loopbackHost(public.Hostname()):
			add("dev_login cannot be combined with a public_url that is not loopback (%q): a published instance is not a development instance", c.PublicURL)
		case httpErr == nil && !loopbackHost(httpHost):
			add("dev_login requires http_addr on a loopback address, got %q", c.HTTPAddr)
		}
	}

	// Browser registration is only meaningful on an origin a browser will trust
	// with a passkey, and WebAuthn requires HTTPS for everything but localhost.
	if c.OpenRegistration {
		switch {
		case public == nil:
			add("open_registration requires public_url: registration is a browser flow on the page's origin")
		case public.Scheme != "https":
			add("open_registration requires an https public_url, got %q", c.PublicURL)
		}
	}
	if role := strings.TrimSpace(c.OpenRegistrationRole); role != "" {
		r, err := access.ParseRole(role)
		switch {
		case err != nil:
			add("open_registration_role: %v", err)
		case r.AtLeast(access.Runner):
			// Anyone may sign up on an instance that opened registration; running
			// repository code and publishing its outputs is not something a stranger
			// should be able to do by typing a name.
			add("open_registration_role must be none, reader or contributor, got %q: self-registration cannot grant runner, review or branch rights", role)
		}
	}

	// Sizes and limits. Zero means "no bound" for the push limits and "default"
	// for the rest, which the doc comments already explain; negative is always a
	// mistake.
	for _, s := range []struct {
		name string
		v    int64
	}{
		{"max_blob_bytes", c.MaxBlobBytes},
		{"receive_max_bytes", c.ReceiveMaxBytes},
		{"lfs_object_max_bytes", c.LFSObjectMaxBytes},
		{"lfs_warn_bytes", c.LFSWarnBytes},
		{"pages_cache_bytes", c.PagesCacheBytes},
		{"repo_max_metadata_bytes", c.RepoMaxMetadataBytes},
		{"repo_max_bytes", c.RepoMaxBytes},
		{"repo_max_lfs_bytes", c.RepoMaxLFSBytes},
	} {
		if s.v < 0 {
			add("%s must not be negative, got %d", s.name, s.v)
		}
	}
	if c.MaxBlobBytes > 0 && c.ReceiveMaxBytes > 0 && c.ReceiveMaxBytes < c.MaxBlobBytes {
		add("receive_max_bytes (%d) is smaller than max_blob_bytes (%d), so no push containing a permitted file could be accepted",
			c.ReceiveMaxBytes, c.MaxBlobBytes)
	}
	if c.LeaseSeconds < 0 || c.LeaseSeconds > 3600 {
		add("lease_seconds must be between 0 and 3600, got %d: a longer lease hands a dead runner's job to nobody", c.LeaseSeconds)
	}
	if c.MaxJobsPerRepo < 0 {
		add("max_jobs_per_repo must not be negative, got %d", c.MaxJobsPerRepo)
	}
	if c.RepoMaxRefs < 0 {
		add("repo_max_refs must not be negative, got %d", c.RepoMaxRefs)
	}
	if c.RepoMaxMetadataEntries < 0 {
		add("repo_max_metadata_entries must not be negative, got %d", c.RepoMaxMetadataEntries)
	}
	if c.ContributorWritesPerHour < 0 {
		add("contributor_writes_per_hour must not be negative, got %d", c.ContributorWritesPerHour)
	}
	if c.PagesProcs < 0 || c.PagesProcs > 64 {
		add("pages_procs must be between 0 and 64, got %d", c.PagesProcs)
	}
	if c.SSHMaxConnections < 0 {
		add("ssh_max_connections must not be negative, got %d", c.SSHMaxConnections)
	}
	if c.SSHMaxGitProcesses < 0 {
		add("ssh_max_git_processes must not be negative, got %d", c.SSHMaxGitProcesses)
	}
	if c.SSHHandshakeTimeoutSeconds < 0 || c.SSHHandshakeTimeoutSeconds > 300 {
		add("ssh_handshake_timeout_seconds must be between 0 and 300, got %d", c.SSHHandshakeTimeoutSeconds)
	}
	if c.GitHTTPMaxConcurrent < 0 {
		add("git_http_max_concurrent must not be negative, got %d", c.GitHTTPMaxConcurrent)
	}
	if c.GitHTTPMaxPerClient < 0 {
		add("git_http_max_per_client must not be negative, got %d", c.GitHTTPMaxPerClient)
	}
	if c.GitHTTPTimeoutSeconds < 0 {
		add("git_http_timeout_seconds must not be negative, got %d", c.GitHTTPTimeoutSeconds)
	}

	// ACME. The certificate authority gets one address to complain to and one
	// directory to fetch, and a mistyped directory URL is a failed renewal weeks
	// after the typo.
	if e := strings.TrimSpace(c.ACMEEmail); e != "" && !emailRE.MatchString(e) {
		add("acme_email must be a single email address, got %q", e)
	}
	for _, d := range c.ACMEDomains {
		if !validDNSSuffix(d) || !strings.Contains(d, ".") {
			add("acme_domains: %q is not a fully qualified host name", d)
		}
	}
	if raw := strings.TrimSpace(c.ACMEDirectoryURL); raw != "" {
		u, err := url.Parse(raw)
		switch {
		case err != nil:
			add("acme_directory_url: %v", err)
		case u.Scheme != "https":
			add("acme_directory_url must be https, got %q", raw)
		case u.Host == "":
			add("acme_directory_url must name a host, got %q", raw)
		case u.RawQuery != "" || u.Fragment != "":
			add("acme_directory_url must not carry a query or fragment, got %q", raw)
		}
	}
	if strings.TrimSpace(c.HTTPSAddr) != "" && len(c.ACMEDomains) == 0 &&
		(public == nil || public.Hostname() == "") {
		add("https_addr needs acme_domains or an https public_url: without a name there is no certificate to obtain")
	}

	if len(problems) == 0 {
		return nil
	}
	return errors.New("invalid configuration:\n  - " + strings.Join(problems, "\n  - "))
}

// ParsePublicURL validates an instance's canonical browser origin. An empty value
// is valid: an instance may have no browser entry point. A trailing slash is
// ignored by BaseURL, so it is accepted here.
func ParsePublicURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("public_url: %v", err)
	}
	switch {
	case u.Scheme != "https" && u.Scheme != "http":
		return nil, fmt.Errorf("public_url must start with https:// or http://, got %q", raw)
	case u.User != nil:
		return nil, fmt.Errorf("public_url must not carry a user or password: %q", raw)
	case u.RawQuery != "" || u.Fragment != "":
		return nil, fmt.Errorf("public_url must not carry a query or fragment: %q", raw)
	case u.Path != "" && u.Path != "/":
		return nil, fmt.Errorf("public_url must be an origin with no path, got %q", raw)
	case u.Hostname() == "":
		return nil, fmt.Errorf("public_url must name a host: %q", raw)
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("public_url has an invalid port: %q", p)
		}
	}
	if !validDNSSuffix(u.Hostname()) && net.ParseIP(u.Hostname()) == nil {
		return nil, fmt.Errorf("public_url host %q is not a host name or address", u.Hostname())
	}
	return u, nil
}

// splitAddr parses host:port as the listeners need it. An empty host is valid and
// means every interface; the port must be a number, because a listener whose port
// is a name is a listener that can be steered by /etc/services.
func splitAddr(name, addr string) (host string, port int, err error) {
	addr = strings.TrimSpace(addr)
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0, fmt.Errorf("%s must be host:port, got %q: %v", name, addr, err)
	}
	n, err := strconv.Atoi(p)
	if err != nil || n < 0 || n > 65535 {
		return "", 0, fmt.Errorf("%s has an invalid port %q", name, p)
	}
	return host, n, nil
}

// loopbackHost is the single definition of "only reachable from this machine"
// that both validation and the request check use.
func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// validDNSSuffix accepts a bare lower-case DNS name. It is used for pages_domain,
// where a visitor's Host header is matched against the suffix, so a value with a
// slash or a port would silently match nothing.
func validDNSSuffix(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 253 || strings.HasSuffix(s, ".") {
		return false
	}
	return dnsNameRE.MatchString(s)
}

// validRefName rejects a pages_ref git would refuse, plus the shapes that are
// legal but never a branch: leading dash, dot components, control characters.
func validRefName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "/") ||
		strings.HasSuffix(name, "/") || strings.HasSuffix(name, ".lock") ||
		strings.ContainsAny(name, " ~^:?*[\\") || strings.Contains(name, "..") ||
		strings.Contains(name, "@{") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}
