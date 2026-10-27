package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/rodent-software/vole/internal/secure"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/rodent-software/vole/forge/config"
	"github.com/rodent-software/vole/forge/repo"
	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

// acmeSetup owns the certificates for the HTTPS listener. Certificates are
// obtained on demand from an ACME certificate authority and reused from a
// directory cache, so a restart does not ask for them again.
type acmeSetup struct {
	manager *autocert.Manager
	hosts   map[string]bool
	// pages is the site suffix. A host under it is eligible for a certificate
	// when it names a repository that is publicly readable, which keeps an
	// arbitrary Host header (or a private repository's name) from asking the
	// certificate authority for a new name.
	pages     string
	site      func(string) bool
	httpsPort string
}

// newACME builds the certificate manager when https_addr is set. It returns nil
// for an instance that lets a proxy terminate TLS. sitePublic reports whether a
// repository is publicly readable, for site hostnames.
func newACME(cfg *config.Config, sitePublic func(string) bool) (*acmeSetup, error) {
	if strings.TrimSpace(cfg.HTTPSAddr) == "" {
		return nil, nil
	}

	hosts := make(map[string]bool)
	for _, raw := range cfg.ACMEDomains {
		host, err := certificateHost(raw)
		if err != nil {
			return nil, fmt.Errorf("acme_domains: %w", err)
		}
		hosts[host] = true
	}
	if strings.TrimSpace(cfg.PublicURL) != "" {
		u, err := url.Parse(strings.TrimSpace(cfg.PublicURL))
		if err != nil || u.Hostname() == "" {
			return nil, fmt.Errorf("https_addr requires public_url to name a host: %q", cfg.PublicURL)
		}
		if u.Scheme != "https" {
			return nil, fmt.Errorf("https_addr requires an https public_url, got %q", cfg.PublicURL)
		}
		host, err := certificateHost(u.Hostname())
		if err != nil {
			return nil, fmt.Errorf("public_url: %w", err)
		}
		hosts[host] = true
	}
	if len(hosts) == 0 {
		return nil, errors.New("https_addr is set but there is no certificate host: set public_url or acme_domains")
	}

	a := &acmeSetup{
		hosts:     hosts,
		site:      sitePublic,
		httpsPort: listenPort(cfg.HTTPSAddr),
	}
	if strings.TrimSpace(cfg.PagesDomain) != "" {
		domain, err := certificateHost(cfg.PagesDomain)
		if err != nil {
			return nil, fmt.Errorf("pages_domain: %w", err)
		}
		a.pages = domain
	}

	cachePath := cfg.ACMECachePath()
	// The cache holds the ACME account key. Create it up front so a permissions
	// mistake is a startup error, not a failed handshake the first time somebody
	// visits.
	if err := secure.Mkdir(cachePath); err != nil {
		return nil, fmt.Errorf("acme cache %s: %w", cachePath, err)
	}
	a.manager = &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		Cache:      autocert.DirCache(cachePath),
		HostPolicy: a.allows,
		Email:      strings.TrimSpace(cfg.ACMEEmail),
	}
	if directory := strings.TrimSpace(cfg.ACMEDirectoryURL); directory != "" {
		u, err := url.Parse(directory)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("acme_directory_url %q is not an http(s) URL", directory)
		}
		a.manager.Client = &acme.Client{DirectoryURL: directory}
	}
	return a, nil
}

// tlsConfig is suitable for http.Server.ServeTLS. The manager answers
// tls-alpn-01 challenges through the same listener that serves the forge.
func (a *acmeSetup) tlsConfig() *tls.Config {
	cfg := a.manager.TLSConfig()
	cfg.MinVersion = tls.VersionTLS12
	return cfg
}

// httpHandler answers ACME HTTP-01 challenges and sends every other request to
// the HTTPS listener. Keeping it on a real HTTP listener also makes a blocked
// tls-alpn-01 challenge recoverable through HTTP-01.
func (a *acmeSetup) httpHandler() http.Handler {
	return a.manager.HTTPHandler(http.HandlerFunc(a.redirectToHTTPS))
}

func (a *acmeSetup) redirectToHTTPS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "use HTTPS", http.StatusBadRequest)
		return
	}
	host := requestHost(r.Host)
	if err := a.allows(r.Context(), host); err != nil {
		http.NotFound(w, r)
		return
	}
	if a.httpsPort != "" && a.httpsPort != "443" {
		host = net.JoinHostPort(host, a.httpsPort)
	}
	http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusMovedPermanently)
}

// allows is the autocert HostPolicy. Exact names come from public_url and
// acme_domains. Site names are allowed only while the repository they name is
// publicly readable.
func (a *acmeSetup) allows(_ context.Context, host string) error {
	host = requestHost(host)
	if a.hosts[host] {
		return nil
	}
	if a.pages != "" {
		suffix := "." + a.pages
		if strings.HasSuffix(host, suffix) {
			name := strings.TrimSuffix(host, suffix)
			if repo.ValidateName(name) == nil && (a.site == nil || a.site(name)) {
				return nil
			}
		}
	}
	return fmt.Errorf("acme: host %q is not configured for automatic certificates", host)
}

// hostNames is the configured certificate set, sorted for a startup log.
func (a *acmeSetup) hostNames() []string {
	out := make([]string, 0, len(a.hosts))
	for host := range a.hosts {
		out = append(out, host)
	}
	sort.Strings(out)
	return out
}

func certificateHost(raw string) (string, error) {
	host := normalizeHost(raw)
	if host == "" {
		return "", errors.New("empty host name")
	}
	if strings.Contains(host, "*") {
		return "", fmt.Errorf("%q: wildcards are not supported; name each host", raw)
	}
	if strings.Contains(host, "://") || strings.ContainsAny(host, "/:@ \t") {
		return "", fmt.Errorf("%q: use a bare host name, not a URL or address", raw)
	}
	if net.ParseIP(host) != nil {
		return "", fmt.Errorf("%q: IP addresses are not supported", raw)
	}
	if !strings.Contains(host, ".") {
		return "", fmt.Errorf("%q: use a fully qualified domain name", raw)
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("%q: invalid DNS name", raw)
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return "", fmt.Errorf("%q: invalid DNS name", raw)
			}
		}
	}
	return host, nil
}

func normalizeHost(host string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), ".")
}

// requestHost drops a port from a Host header without treating an IPv6 literal
// as a host and port pair.
func requestHost(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return normalizeHost(host)
	}
	return normalizeHost(hostport)
}

func listenPort(addr string) string {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	return port
}
