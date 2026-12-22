package config

import (
	"strings"
	"testing"

	"rodent.software/vole/forge/identity"
)

// TestDefaultsAreValid is the promise of a config file that does not exist:
// `vole serve` works out of the box, so the defaults must pass the same check a
// hand-written file does.
func TestDefaultsAreValid(t *testing.T) {
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("built-in defaults do not validate:\n%v", err)
	}
}

// TestAFrontDoorConfigurationIsValid is the other half: the settings the socket
// mode requires are enough, and nothing about the front door is rejected when it
// is fully configured.
func TestAFrontDoorConfigurationIsValid(t *testing.T) {
	t.Parallel()
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.SSHListen = SSHListenSocket
	cfg.SSHAddr = "0.0.0.0:22"
	cfg.SSHPublicHostKeyFile = "/etc/ssh/ssh_host_ed25519_key.pub"
	cfg.SSHUser = "vole-git"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("a complete front door does not validate:\n%v", err)
	}
}

func TestValidationRefusesUnsafeCombinations(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		tweak func(*Config)
		want  string
	}{
		{
			name:  "an unknown ssh mode",
			tweak: func(c *Config) { c.SSHListen = "ftp" },
			want:  `ssh_listen must be "tcp", "socket", "auto", or "none"`,
		},
		{
			name: "a front door with nothing for a job to verify",
			tweak: func(c *Config) {
				c.SSHListen = SSHListenSocket
				c.SSHAddr = "0.0.0.0:22"
			},
			want: `ssh_listen = "socket" needs ssh_public_host_key_file`,
		},
		{
			name: "a front door with a port in its clone URLs",
			tweak: func(c *Config) {
				c.SSHListen = SSHListenSocket
				c.SSHPublicHostKeyFile = "/etc/ssh/ssh_host_ed25519_key.pub"
			},
			want: `ssh_addr must not put another port in clone URLs`,
		},
		{
			name:  "the service account as the ssh account",
			tweak: func(c *Config) { c.SSHUser = "vole" },
			want:  "ssh_user cannot be",
		},
		{
			name:  "an ssh account name that is not an account name",
			tweak: func(c *Config) { c.SSHUser = "Git User" },
			want:  "ssh_user must be a plain account name",
		},
		{
			name:  "a relative public host key",
			tweak: func(c *Config) { c.SSHPublicHostKeyFile = "ssh_host_ed25519_key.pub" },
			want:  "ssh_public_host_key_file must be an absolute path",
		},
		{
			// sshd runs the forced command from its own working directory, so a
			// relative socket path would point at a file nobody created.
			name:  "a relative ssh socket",
			tweak: func(c *Config) { c.SSHSocket = "run/ssh.sock" },
			want:  "ssh_socket must be an absolute path",
		},
		{
			name:  "dev_login without dev_only",
			tweak: func(c *Config) { c.DevLogin = "keenan" },
			want:  "dev_login requires dev_only",
		},
		{
			name: "dev_login next to a public url",
			tweak: func(c *Config) {
				c.DevOnly, c.DevLogin = true, "keenan"
				c.PublicURL = "https://forge.example.com"
			},
			want: "cannot be combined with a public_url",
		},
		{
			name: "dev_login next to an https listener",
			tweak: func(c *Config) {
				c.DevOnly, c.DevLogin = true, "keenan"
				c.HTTPSAddr = ":443"
				c.ACMEDomains = []string{"forge.example.com"}
			},
			want: "cannot be combined with https_addr",
		},
		{
			name: "dev_login on a public listener",
			tweak: func(c *Config) {
				c.DevOnly, c.DevLogin = true, "keenan"
				c.HTTPAddr = "0.0.0.0:8080"
			},
			want: "loopback address",
		},
		{
			name: "dev_login naming nothing",
			tweak: func(c *Config) {
				c.DevOnly, c.DevLogin = true, "Keenan!"
			},
			want: "must name an account",
		},
		{
			name:  "open_registration without a public url",
			tweak: func(c *Config) { c.OpenRegistration = true },
			want:  "open_registration requires public_url",
		},
		{
			name: "open_registration on plain http",
			tweak: func(c *Config) {
				c.OpenRegistration = true
				c.PublicURL = "http://forge.example.com"
			},
			want: "requires an https public_url",
		},
		{
			name:  "self-registration granting admin",
			tweak: func(c *Config) { c.OpenRegistrationRole = "admin" },
			want:  "none, reader or contributor",
		},
		{
			name:  "an unknown self-registration role",
			tweak: func(c *Config) { c.OpenRegistrationRole = "root" },
			want:  "unknown role",
		},
		{
			name:  "self-registration granting runner",
			tweak: func(c *Config) { c.OpenRegistrationRole = "runner" },
			want:  "none, reader or contributor",
		},
		{
			name:  "self-registration granting maintain",
			tweak: func(c *Config) { c.OpenRegistrationRole = "maintain" },
			want:  "none, reader or contributor",
		},
		{
			name:  "public_url with a path",
			tweak: func(c *Config) { c.PublicURL = "https://forge.example.com/vole" },
			want:  "no path",
		},
		{
			name:  "public_url with credentials",
			tweak: func(c *Config) { c.PublicURL = "https://user:pw@forge.example.com" },
			want:  "user or password",
		},
		{
			name:  "public_url with a query",
			tweak: func(c *Config) { c.PublicURL = "https://forge.example.com/?x=1" },
			want:  "query or fragment",
		},
		{
			name:  "public_url with another scheme",
			tweak: func(c *Config) { c.PublicURL = "ftp://forge.example.com" },
			want:  "must start with",
		},
		{
			name:  "pages_domain as a URL",
			tweak: func(c *Config) { c.PagesDomain = "https://pages.example.com" },
			want:  "pages_domain",
		},
		{
			name:  "pages_domain with a port",
			tweak: func(c *Config) { c.PagesDomain = "pages.example.com:8080" },
			want:  "pages_domain",
		},
		{
			name:  "pages_ref with a space",
			tweak: func(c *Config) { c.PagesRef = "my pages" },
			want:  "pages_ref",
		},
		{
			name:  "pages_ref naming the artifacts branch",
			tweak: func(c *Config) { c.PagesRef = "paca" },
			want:  "artifacts branch",
		},
		{
			name:  "a negative size",
			tweak: func(c *Config) { c.LFSObjectMaxBytes = -1 },
			want:  "must not be negative",
		},
		{
			name: "a push cap smaller than a file cap",
			tweak: func(c *Config) {
				c.MaxBlobBytes = 100 << 20
				c.ReceiveMaxBytes = 1 << 10
			},
			want: "smaller than max_blob_bytes",
		},
		{
			name:  "a lease longer than an hour",
			tweak: func(c *Config) { c.LeaseSeconds = 7200 },
			want:  "lease_seconds",
		},
		{
			name:  "an http listener",
			tweak: func(c *Config) { c.HTTPAddr = "8080" },
			want:  "http_addr must be host:port",
		},
		{
			name:  "a named port",
			tweak: func(c *Config) { c.SSHAddr = "127.0.0.1:ssh" },
			want:  "invalid port",
		},
		{
			name:  "https with no name to certify",
			tweak: func(c *Config) { c.HTTPSAddr = ":443" },
			want:  "https_addr needs acme_domains",
		},
		{
			name:  "an acme email list",
			tweak: func(c *Config) { c.ACMEEmail = "a@example.com, b@example.com" },
			want:  "acme_email",
		},
		{
			name: "an acme domain that is a URL",
			tweak: func(c *Config) {
				c.HTTPSAddr = ":443"
				c.ACMEDomains = []string{"https://forge.example.com"}
			},
			want: "acme_domains",
		},
		{
			name:  "an acme directory that is not https",
			tweak: func(c *Config) { c.ACMEDirectoryURL = "http://acme.example.com/directory" },
			want:  "acme_directory_url must be https",
		},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := Load("")
			if err != nil {
				t.Fatal(err)
			}
			c.tweak(cfg)
			err = cfg.Validate()
			if err == nil {
				t.Fatalf("%s was accepted", c.name)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("refusal did not say %q:\n%v", c.want, err)
			}
		})
	}
}

// TestValidationAcceptsDevelopmentConfiguration: a working preview setup has to
// pass, or the guard becomes something people work around.
func TestValidationAcceptsDevelopmentConfiguration(t *testing.T) {
	t.Parallel()
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DevOnly = true
	cfg.DevLogin = "keenan"
	cfg.PublicURL = "http://127.0.0.1:8080"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("a development instance was refused:\n%v", err)
	}
}

func TestValidationAcceptsProductionConfiguration(t *testing.T) {
	t.Parallel()
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.PublicURL = "https://forge.example.com/"
	cfg.OpenRegistration = true
	cfg.OpenRegistrationRole = "contribute"
	cfg.HTTPSAddr = ":443"
	cfg.HTTPAddr = ":80"
	cfg.ACMEDomains = []string{"forge.example.com", "pages.example.com"}
	cfg.ACMEEmail = "admin@example.com"
	cfg.PagesDomain = "pages.example.com"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("a production configuration was refused:\n%v", err)
	}
}

func TestValidationReportsEveryProblem(t *testing.T) {
	t.Parallel()
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.PagesDomain = "not a domain"
	cfg.LeaseSeconds = -5
	cfg.OpenRegistrationRole = "root"
	verr := cfg.Validate()
	if verr == nil {
		t.Fatal("three bad settings were accepted")
	}
	for _, want := range []string{"pages_domain", "lease_seconds", "open_registration_role"} {
		if !strings.Contains(verr.Error(), want) {
			t.Errorf("one error did not name %s:\n%v", want, verr)
		}
	}
}

// TestAccountNameRuleMatchesRoster keeps the duplicated rule in step. config is
// the leaf package, so it does not import the roster just to ask whether a name
// could be an account.
func TestAccountNameRuleMatchesRoster(t *testing.T) {
	t.Parallel()
	names := []string{
		"keenan", "ab", "a-b_c9", "", "a", "Keenan", "-keenan", "keenan-", "k" + strings.Repeat("x", 32),
		"keenan!", "keenan smith", "1keenan",
	}
	for _, name := range names {
		want := identity.ValidateName(name) == nil
		if got := accountNameRE.MatchString(name); got != want {
			t.Errorf("accountNameRE(%q) = %v, roster says %v", name, got, want)
		}
	}
}
