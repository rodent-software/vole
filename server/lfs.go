package server

// LFS over the read path. Like everything else on HTTP, downloads are anonymous
// and gated only by the repository's default role: a private repository answers
// 404, not 403. Uploads are refused here on purpose — the write transport is
// SSH, where the key at the handshake is the identity that owns the bytes.

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/rodent-software/vole/core/lfs"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/repo"
)

const (
	batchBodyLimit = 4 << 20 // a batch of 4 MiB of oids is already absurd
	objectShard    = "/info/lfs/"
)

// lfsRepo resolves the repository named in an LFS URL and applies the read
// rule. It writes the response itself when the repository is not readable.
func (s *Server) lfsRepo(w http.ResponseWriter, r *http.Request) (*repo.Meta, bool) {
	name := strings.TrimSuffix(r.PathValue("name"), ".git")
	m, err := s.Repos.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return nil, false
	}
	a, err := m.ACL()
	if err != nil {
		s.Log.Error("read acl", "repo", name, "err", err)
		http.Error(w, "repository unavailable", http.StatusInternalServerError)
		return nil, false
	}
	if !a.Can("", access.Read) {
		http.NotFound(w, r)
		return nil, false
	}
	return m, true
}

// LFSBatch implements POST /git/<name>.git/info/lfs/objects/batch.
func (s *Server) LFSBatch(w http.ResponseWriter, r *http.Request) {
	m, ok := s.lfsRepo(w, r)
	if !ok {
		return
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, lfs.MediaType) {
		lfs.WriteError(w, http.StatusUnsupportedMediaType,
			"vole: expected Content-Type %s, got %q", lfs.MediaType, ct)
		return
	}
	var req lfs.BatchRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, batchBodyLimit))
	if err := dec.Decode(&req); err != nil {
		lfs.WriteError(w, http.StatusBadRequest, "vole: malformed batch request: %v", err)
		return
	}
	switch req.Operation {
	case "download":
	case "upload":
		lfs.WriteError(w, http.StatusForbidden,
			"vole: LFS uploads are not accepted over HTTP. Push over SSH — `git push` on an ssh remote sends the objects through the same key that pushes the pointer files.")
		return
	default:
		lfs.WriteError(w, http.StatusBadRequest, "vole: unsupported operation %q", req.Operation)
		return
	}
	if len(req.Objects) == 0 {
		lfs.WriteError(w, http.StatusBadRequest, "vole: batch request lists no objects")
		return
	}
	if req.HashAlgo != "" && req.HashAlgo != "sha256" {
		lfs.WriteError(w, http.StatusBadRequest, "vole: only sha256 object ids are supported, not %q", req.HashAlgo)
		return
	}

	base := s.lfsObjectBase(r, m.Name)
	out := lfs.BatchResponse{Transfer: "basic", HashAlgo: "sha256"}
	for _, o := range req.Objects {
		item := lfs.ObjectResponse{OID: o.OID, Size: o.Size}
		switch {
		case !lfs.ValidOID(o.OID):
			item.Error = &lfs.ObjectError{Code: 422, Message: "malformed object id"}
		default:
			if size, err := s.LFS.Stat(m.Name, o.OID); err == nil {
				item.Size = size
				item.Actions = map[string]lfs.Action{
					"download": {Href: base + "/" + o.OID},
				}
			} else if errors.Is(err, lfs.ErrNotFound) {
				item.Error = &lfs.ObjectError{Code: 404, Message: "object not found on this server"}
			} else {
				s.Log.Error("lfs stat", "repo", m.Name, "oid", o.OID, "err", err)
				item.Error = &lfs.ObjectError{Code: 500, Message: "store unavailable"}
			}
		}
		out.Objects = append(out.Objects, item)
	}

	w.Header().Set("Content-Type", lfs.MediaType)
	if err := json.NewEncoder(w).Encode(out); err != nil {
		s.Log.Error("lfs batch response", "repo", m.Name, "err", err)
	}
}

// LFSObject implements GET /git/<name>.git/info/lfs/objects/<oid>. The object id
// is its own ETag, so a client that already has the bytes never asks twice.
func (s *Server) LFSObject(w http.ResponseWriter, r *http.Request) {
	m, ok := s.lfsRepo(w, r)
	if !ok {
		return
	}
	oid := r.PathValue("oid")
	if !lfs.ValidOID(oid) {
		http.Error(w, "vole: malformed object id", http.StatusBadRequest)
		return
	}
	f, size, err := s.LFS.Open(m.Name, oid)
	if err != nil {
		if errors.Is(err, lfs.ErrNotFound) {
			http.Error(w, "vole: object not found", http.StatusNotFound)
			return
		}
		s.Log.Error("lfs open", "repo", m.Name, "oid", oid, "err", err)
		http.Error(w, "vole: store unavailable", http.StatusInternalServerError)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("ETag", `"`+oid+`"`)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	if r.Method == http.MethodHead {
		return
	}
	if _, err := io.Copy(w, f); err != nil {
		// The client hung up; nothing to report to it.
		s.Log.Debug("lfs download interrupted", "repo", m.Name, "oid", oid, "err", err)
	}
}

// lfsObjectBase is where download hrefs point. The configured public_url wins when
// there is one: these hrefs are followed by git-lfs, so a Host header an attacker
// chose would send the client to a host the attacker chose. Without a public_url
// the origin the client used is the only thing there is, and the forwarding header
// is believed only when the instance declares a trusted proxy.
func (s *Server) lfsObjectBase(r *http.Request, name string) string {
	base := ""
	if s.Cfg != nil {
		base = s.Cfg.BaseURL()
	}
	if base == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		if s.Cfg != nil && strings.TrimSpace(s.Cfg.GitHTTPClientIPHeader) != "" {
			if p := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))); p == "https" || p == "http" {
				scheme = p
			}
		}
		base = scheme + "://" + r.Host
	}
	return base + "/git/" + name + ".git" + objectShard + "objects"
}
