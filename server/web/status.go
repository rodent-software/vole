package web

// The status tabs on the Admin page report how much disk the instance uses, what
// the LFS pool contains, and whether people are reading it. They expose counts and
// sizes, never repository contents; /-/healthz remains the separate liveness probe.

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/pageview"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/internal/storage"
)

const statusStatsTTL = 30 * time.Second

type statusObjectCount struct {
	Objects int
	Bytes   int64
}

type statusStorageView struct {
	Used       int64
	Files      int
	Categories []storage.Category
	Disk       storage.Disk
	DiskErr    string
	Err        string
	Measured   time.Time
}

type statusLFSView struct {
	Total     statusObjectCount
	Artifacts statusObjectCount
	Other     statusObjectCount
	Err       string
	Disabled  bool
}

type statusViewsView struct {
	Today    pageview.Count
	Week     pageview.Count
	Month    pageview.Count
	Err      string
	Disabled bool
}

type statusSetting struct {
	Key   string
	Value string
	Note  string
	Warn  bool
}

type statusSettingGroup struct {
	Name     string
	Settings []statusSetting
}

type statusConfigView struct {
	Path   string
	Loaded bool
	Groups []statusSettingGroup
}

// statusCache keeps the filesystem walks off the request path when somebody
// refreshes the status page repeatedly. Page-view counters are cheap to query and
// are not cached.
type statusCache struct {
	mu         sync.Mutex
	at         time.Time
	storage    storage.Stats
	storageErr error
	lfs        statusLFSView
}

// StatusRedirect keeps old links working: the status tabs now live on the Admin
// page, and the tab name is preserved so a bookmark lands on the same section.
func (w *Web) StatusRedirect(rw http.ResponseWriter, r *http.Request) {
	target := "/-/admin"
	if tab := adminTabFrom(r.URL.Query().Get("tab")); tab != "overview" {
		target += "?tab=" + url.QueryEscape(tab)
	}
	http.Redirect(rw, r, target, http.StatusMovedPermanently)
}

// fillStatusView reads the instance state the status tabs show. It is a method on
// the Admin view because those tabs are sections of that page, not a page of
// their own; each branch reads only what its tab renders.
func (w *Web) fillStatusView(r *http.Request, view *adminPageView) {
	tab := view.Tab
	if tab == "overview" {
		if w.Ident != nil {
			view.Accounts = w.Ident.Snapshot().Count
		}
		if w.Repos != nil {
			if repos, err := w.Repos.List(); err == nil {
				view.Repos = len(repos)
			}
		}
		if w.PageViews != nil {
			stats, err := w.PageViews.Stats(time.Now().UTC())
			view.Views = statusViewsView{Today: stats.Today, Week: stats.Week, Month: stats.Month}
			if err != nil {
				view.Views.Err = err.Error()
			}
		} else {
			view.Views.Disabled = true
		}

		// The overview is the whole admin surface at a glance, so it repeats the
		// head of the other tabs rather than making the reader visit each one.
		view.AccountSummary = w.accountSummary()
		view.RecentAudit = w.recentAudit()
		view.ConfigWarnings = w.configWarnings()
	}
	if tab == "storage" || tab == "overview" {
		if w.Cfg != nil {
			st, err, lfs := w.instanceStats()
			view.Storage = statusStorageView{
				Used: st.Bytes, Files: st.Files, Disk: st.Disk, DiskErr: st.DiskErr,
				Measured: st.Measured,
			}
			if err != nil {
				view.Storage.Err = err.Error()
			}
			for _, c := range st.Categories {
				if c.Bytes > 0 || c.Files > 0 {
					view.Storage.Categories = append(view.Storage.Categories, c)
				}
			}
			view.LFS = lfs
		}
	}
	if tab == "runners" {
		sessions, queue, runnerProblems := w.runnerStatus()
		view.RunnerSessions, view.RunnerQueue = sessions, queue
		view.RunnerWindow = presenceWindow.String()
		view.RunnerErr = strings.Join(runnerProblems, "; ")
	}
	// Configuration is host-level detail. The page is instance-admin only, so it
	// can show the effective values; the file itself may be package-owned and is
	// never edited here.
	if tab == "configuration" && w.Cfg != nil {
		view.Config = w.statusConfig()
		view.InstanceRepo = w.instanceRepoView(r)
	}
}

// configWarnings collects the configuration settings worth a second look: a
// development-only switch, or a browser that cannot sign anyone in. The full
// configuration tab lists every value; this is only what would surprise an
// operator reading the overview.
func (w *Web) configWarnings() []statusSetting {
	var out []statusSetting
	if w.Auth == nil || !w.Auth.Enabled() {
		note := ""
		if w.Auth != nil {
			note = w.Auth.Disabled
		}
		out = append(out, statusSetting{Key: "browser sign-in", Value: "disabled", Note: note, Warn: true})
	}
	if w.Cfg == nil {
		return out
	}
	for _, group := range w.statusConfig().Groups {
		for _, setting := range group.Settings {
			if setting.Warn {
				out = append(out, setting)
			}
		}
	}
	return out
}

func (w *Web) instanceStats() (storage.Stats, error, statusLFSView) {
	c := &w.statusCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < statusStatsTTL {
		return c.storage, c.storageErr, c.lfs
	}
	st, err := storage.Measure(w.Cfg.DataDir)
	c.storage, c.storageErr = st, err
	c.lfs = w.lfsUsage()
	c.at = time.Now()
	return c.storage, c.storageErr, c.lfs
}

// lfsUsage classifies the object pool by what the run queue says produced each
// object. The pool itself is the only source of sizes: a stale run row must not
// make the storage numbers disagree with the files on disk.
func (w *Web) lfsUsage() statusLFSView {
	var v statusLFSView
	if w.LFS == nil {
		v.Disabled = true
		return v
	}
	artifacts := map[string]bool{}
	var problems []string
	if w.Runs != nil {
		artifactOIDs, err := w.Runs.ArtifactOIDs()
		if err != nil {
			problems = append(problems, "run artifacts: "+err.Error())
		} else {
			artifacts = objectSet(artifactOIDs)
		}
	}
	err := w.LFS.Walk(func(oid string, size int64) error {
		v.Total.Objects++
		v.Total.Bytes += size
		switch {
		case artifacts[oid]:
			v.Artifacts.Objects++
			v.Artifacts.Bytes += size
		default:
			v.Other.Objects++
			v.Other.Bytes += size
		}
		return nil
	})
	if err != nil {
		problems = append(problems, err.Error())
	}
	v.Err = strings.Join(problems, "; ")
	return v
}

func objectSet(refs map[string][]string) map[string]bool {
	set := make(map[string]bool)
	for _, oids := range refs {
		for _, oid := range oids {
			if oid != "" {
				set[oid] = true
			}
		}
	}
	return set
}

func (w *Web) statusConfig() *statusConfigView {
	cfg := w.Cfg
	v := &statusConfigView{Path: cfg.Path, Loaded: cfg.Loaded}

	loginDisabled := w.Auth == nil || !w.Auth.Enabled()
	publicNote := ""
	if loginDisabled && w.Auth != nil {
		publicNote = w.Auth.Disabled
	}
	registrationNote := ""
	if cfg.OpenRegistration && loginDisabled {
		registrationNote = "inactive while browser sign-in is disabled"
	}
	instanceNameNote := ""
	if strings.TrimSpace(cfg.InstanceName) == "" {
		instanceNameNote = "default: Vole"
	}
	instanceRepoNote := ""
	if strings.TrimSpace(cfg.InstanceRepo) == "" {
		instanceRepoNote = "customization disabled"
	}

	devOnly := statusSetting{Key: "dev_only", Value: yesNo(cfg.DevOnly)}
	if cfg.DevOnly {
		devOnly.Note = "development instance"
		devOnly.Warn = true
	}
	devLogin := statusSetting{Key: "dev_login", Value: "off"}
	if strings.TrimSpace(cfg.DevLogin) != "" {
		devLogin.Value = cfg.DevLogin
		devLogin.Note = "development-only sign-in"
		devLogin.Warn = true
	}

	httpsNote := ""
	if strings.TrimSpace(cfg.HTTPSAddr) == "" {
		httpsNote = "automatic HTTPS disabled"
	}
	acmeDomainsNote := ""
	if len(cfg.ACMEDomains) == 0 {
		acmeDomainsNote = "derived from public_url"
	}
	acmeCacheNote := ""
	if strings.TrimSpace(cfg.ACMECacheDir) == "" {
		acmeCacheNote = "derived from data_dir"
	}
	secretsKeyNote := "keep this out of a backup of data_dir"
	if strings.TrimSpace(cfg.SecretsKey) == "" {
		secretsKeyNote = "derived from data_dir; keep it out of the data backup"
	}
	pagesNote := ""
	if strings.TrimSpace(cfg.PagesDomain) == "" {
		pagesNote = "sites disabled"
	}
	jobsNote := ""
	if cfg.MaxJobsPerRepo == 0 {
		jobsNote = "unlimited"
	}
	leaseNote := ""
	if cfg.LeaseSeconds <= 0 {
		leaseNote = "default"
	}
	lfsWarnNote := ""
	if cfg.LFSWarnBytes == 0 {
		lfsWarnNote = "warning disabled"
	}
	gitHTTPNote := ""
	if !cfg.GitHTTP {
		gitHTTPNote = "SSH only"
	}
	clientIPNote := "connection address"
	if cfg.GitHTTPClientIPHeader != "" {
		clientIPNote = "from " + cfg.GitHTTPClientIPHeader
	}
	quotaNote := func(limit int64) string {
		if limit == 0 {
			return "unlimited"
		}
		return ""
	}
	perClientNote := "unlimited"
	if cfg.GitHTTPMaxPerClient > 0 {
		perClientNote = ""
	}
	sshConnNote, sshProcNote, sshHandshakeNote := "", "", ""
	// An empty socket means the field was cleared, not defaulted, so the page
	// says so instead of showing a path nothing will create.
	sshSocketNote := ""
	if cfg.SSHSocket == "" {
		sshSocketNote = "the front door cannot reach the service"
	}
	sshListenNote := ""
	if cfg.SSHListen == config.SSHListenSocket {
		sshListenNote = "the system sshd authenticates; this process answers over ssh_socket"
	}
	sshHostKeyNote := ""
	if cfg.SSHListen == config.SSHListenSocket && cfg.SSHPublicHostKeyFile == "" {
		sshHostKeyNote = "missing: a CI job cannot verify sshd"
	}
	if cfg.SSHMaxConnections == 0 {
		sshConnNote = "default: 64"
	}
	if cfg.SSHMaxGitProcesses == 0 {
		sshProcNote = "default: 16"
	}
	if cfg.SSHHandshakeTimeoutSeconds == 0 {
		sshHandshakeNote = "default: 20"
	}

	v.Groups = []statusSettingGroup{
		{Name: "Instance and access", Settings: []statusSetting{
			configSetting("instance_name", cfg.InstanceName, instanceNameNote),
			configSetting("instance_repo", cfg.InstanceRepo, instanceRepoNote),
			configSetting("public_url", cfg.PublicURL, publicNote),
			configSetting("open_registration", yesNo(cfg.OpenRegistration), registrationNote),
			configSetting("open_registration_role", cfg.OpenRegistrationRole, ""),
			devOnly,
			devLogin,
		}},
		{Name: "Listeners and TLS", Settings: []statusSetting{
			configSetting("http_addr", cfg.HTTPAddr, ""),
			configSetting("https_addr", cfg.HTTPSAddr, httpsNote),
			configSetting("ssh_addr", cfg.SSHAddr, ""),
			configSetting("ssh_max_connections", fmt.Sprintf("%d", cfg.SSHMaxConnections), sshConnNote),
			configSetting("ssh_max_git_processes", fmt.Sprintf("%d", cfg.SSHMaxGitProcesses), sshProcNote),
			configSetting("ssh_handshake_timeout_seconds", fmt.Sprintf("%d seconds", cfg.SSHHandshakeTimeoutSeconds), sshHandshakeNote),
			configSetting("ssh_listen", cfg.SSHListen, sshListenNote),
			configSetting("ssh_user", cfg.SSHUser, ""),
			configSetting("ssh_public_host_key_file", cfg.SSHPublicHostKeyFile, sshHostKeyNote),
			configSetting("ssh_socket", cfg.SSHSocket, sshSocketNote),
			configSetting("acme_email", cfg.ACMEEmail, ""),
			configSetting("acme_domains", strings.Join(cfg.ACMEDomains, ", "), acmeDomainsNote),
			configSetting("acme_cache_dir", cfg.ACMECachePath(), acmeCacheNote),
			configSetting("acme_directory_url", cfg.ACMEDirectoryURL, ""),
		}},
		{Name: "Storage and push limits", Settings: []statusSetting{
			configSetting("data_dir", cfg.DataDir, ""),
			configSetting("secrets_key", cfg.SecretsKeyPath(), secretsKeyNote),
			configSetting("max_blob_bytes", byteSetting(cfg.MaxBlobBytes), ""),
			configSetting("receive_max_bytes", byteSetting(cfg.ReceiveMaxBytes), ""),
			configSetting("lfs_object_max_bytes", byteSetting(cfg.LFSObjectMaxBytes), ""),
			configSetting("lfs_warn_bytes", byteSetting(cfg.LFSWarnBytes), lfsWarnNote),
			configSetting("repo_max_refs", fmt.Sprintf("%d", cfg.RepoMaxRefs), quotaNote(int64(cfg.RepoMaxRefs))),
			configSetting("repo_max_metadata_entries", fmt.Sprintf("%d", cfg.RepoMaxMetadataEntries), quotaNote(int64(cfg.RepoMaxMetadataEntries))),
			configSetting("repo_max_metadata_bytes", byteSetting(cfg.RepoMaxMetadataBytes), quotaNote(cfg.RepoMaxMetadataBytes)),
			configSetting("repo_max_bytes", byteSetting(cfg.RepoMaxBytes), quotaNote(cfg.RepoMaxBytes)),
			configSetting("repo_max_lfs_bytes", byteSetting(cfg.RepoMaxLFSBytes), quotaNote(cfg.RepoMaxLFSBytes)),
			configSetting("contributor_writes_per_hour", fmt.Sprintf("%d", cfg.ContributorWritesPerHour), quotaNote(int64(cfg.ContributorWritesPerHour))),
		}},
		{Name: "Anonymous read limits", Settings: []statusSetting{
			configSetting("git_http", yesNo(cfg.GitHTTP), gitHTTPNote),
			configSetting("git_http_max_concurrent", fmt.Sprintf("%d", cfg.GitHTTPMaxConcurrent), ""),
			configSetting("git_http_max_per_client", fmt.Sprintf("%d", cfg.GitHTTPMaxPerClient), perClientNote),
			configSetting("git_http_client_ip_header", cfg.GitHTTPClientIPHeader, clientIPNote),
			configSetting("git_http_timeout_seconds", fmt.Sprintf("%d seconds", cfg.GitHTTPTimeoutSeconds), ""),
		}},
		{Name: "CI", Settings: []statusSetting{
			configSetting("lease_seconds", fmt.Sprintf("%d seconds", int(cfg.Lease().Seconds())), leaseNote),
			configSetting("max_jobs_per_repo", fmt.Sprintf("%d", cfg.MaxJobsPerRepo), jobsNote),
		}},
		{Name: "Sites", Settings: []statusSetting{
			configSetting("pages_domain", cfg.PagesDomain, pagesNote),
			configSetting("pages_ref", cfg.PagesRef, ""),
			configSetting("pages_procs", fmt.Sprintf("%d", cfg.PagesProcs), ""),
			configSetting("pages_cache_bytes", byteSetting(cfg.PagesCacheBytes), ""),
		}},
	}
	return v
}

func configSetting(key, value, note string) statusSetting {
	if strings.TrimSpace(value) == "" {
		value = "not set"
	}
	return statusSetting{Key: key, Value: value, Note: note}
}

func byteSetting(n int64) string {
	return fmt.Sprintf("%s (%d bytes)", format.Bytes(n), n)
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}
