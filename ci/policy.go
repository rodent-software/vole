package ci

// Egress network policy declarations for jobs.
//
// A job that wants to restrict what its NAT network can reach declares a policy:
// a built-in preset (closed/open), a pinned policy file under .vole/policies, or
// an inline v1 policy document. The policy is only a host-enforced L3/L4 IP/CIDR
// filter: it does not inspect DNS names, TLS SNI or HTTP hosts, and it does not
// replace VM isolation. Vole pins the exact policy with the queued run so later
// edits cannot change what an already-queued job enforces.

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// PolicyDir is where repository egress policy files live, relative to the
	// repository root. The layout parallels .vole/images.
	PolicyDir = ".vole/policies"
	// MaxPolicyFileBytes bounds one policy document. A policy is a list of explicit
	// destinations, not a payload.
	MaxPolicyFileBytes = 64 << 10
	// PolicyClosed is Paca's default-deny preset with no allow rules.
	PolicyClosed = "closed"
	// PolicyOpen is Paca's default-allow preset, still useful for its decision log.
	PolicyOpen = "open"
)

var policyNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// IsPolicyPreset reports whether s names one of Paca's built-in presets.
func IsPolicyPreset(s string) bool {
	switch strings.TrimSpace(s) {
	case PolicyClosed, PolicyOpen:
		return true
	}
	return false
}

// PolicyName normalizes a policy-file reference. The extension is optional:
// policy-file: mirror and policy-file: mirror.yaml both name
// .vole/policies/mirror.yaml. A repository-qualified path under .vole/policies/
// is accepted as the same reference.
func PolicyName(s string) (string, error) {
	name := strings.TrimSpace(s)
	name = strings.TrimPrefix(name, "./")
	for _, prefix := range []string{PolicyDir + "/", "policies/"} {
		if strings.HasPrefix(name, prefix) {
			name = strings.TrimPrefix(name, prefix)
			break
		}
	}
	name = strings.TrimSuffix(strings.TrimSuffix(name, ".yaml"), ".yml")
	if strings.ContainsAny(name, `/\`) || !policyNameRE.MatchString(name) {
		return "", fmt.Errorf("%q is not a policy name (1-64 characters: lowercase letters, digits, '.', '_' and '-', starting with a letter or digit)", s)
	}
	return name, nil
}

// PolicyPath is where a normalized policy name lives.
func PolicyPath(name string) string {
	return PolicyDir + "/" + name + ".yaml"
}

// PolicyDigest identifies the exact policy document bytes pinned with a run.
func PolicyDigest(content string) string {
	sum := sha256.Sum256([]byte(content))
	return fmt.Sprintf("%x", sum)
}

// ValidatePolicySource validates an operator-supplied policy source: a Paca
// preset name or a readable host file containing a v1 policy document.
func ValidatePolicySource(source string) error {
	trimmed := strings.TrimSpace(source)
	if trimmed == "" {
		return errors.New("empty policy source")
	}
	if IsPolicyPreset(trimmed) {
		return nil
	}
	return ValidatePolicyFile(trimmed)
}

// ValidatePolicyFile reads and validates one v1 policy document at path.
func ValidatePolicyFile(path string) error {
	if strings.ContainsAny(path, "\x00\r\n") {
		return fmt.Errorf("policy path %q is not one line of text", path)
	}
	data, err := readPolicyFile(path)
	if err != nil {
		return err
	}
	return ValidatePolicy(path, string(data))
}

// ValidatePolicy validates one v1 Paca policy document. It mirrors Paca's own
// schema checks for the fields Vole accepts at workflow validation time; Paca
// still recompiles and validates the layered policy before the guest boots.
func ValidatePolicy(where, content string) error {
	if where == "" {
		where = "policy"
	}
	if len(content) > MaxPolicyFileBytes {
		return fmt.Errorf("%s: file is %d bytes, limit %d", where, len(content), MaxPolicyFileBytes)
	}
	if strings.TrimSpace(content) == "" {
		return fmt.Errorf("%s: file is empty", where)
	}
	var f policyFile
	dec := yaml.NewDecoder(strings.NewReader(content))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return fmt.Errorf("%s: %s", where, tidyPolicyYAMLError(err))
	}
	if f.Version == 0 {
		f.Version = 1
	}
	if f.Version != 1 {
		return fmt.Errorf("%s: unsupported policy version %d (use 1)", where, f.Version)
	}
	f.Default = strings.ToLower(strings.TrimSpace(f.Default))
	if f.Default != "allow" && f.Default != "deny" {
		return fmt.Errorf("%s: default must be allow or deny", where)
	}
	seen := map[string]bool{}
	for i, r := range f.Rules {
		if err := validatePolicyRule(r); err != nil {
			return fmt.Errorf("%s: rule %d: %w", where, i+1, err)
		}
		id := strings.TrimSpace(r.ID)
		if id != "" {
			if seen[id] {
				return fmt.Errorf("%s: duplicate rule id %q", where, id)
			}
			seen[id] = true
		}
	}
	return nil
}

type policyFile struct {
	Version int             `yaml:"version"`
	Default string          `yaml:"default"`
	Rules   []policyRawRule `yaml:"rules"`
}

type policyRawRule struct {
	ID           string         `yaml:"id"`
	Action       string         `yaml:"action"`
	IP           string         `yaml:"ip"`
	Domain       string         `yaml:"domain"`
	HostLoopback bool           `yaml:"host_loopback"`
	Ports        policyPortSpec `yaml:"ports"`
	Protocols    []string       `yaml:"protocols"`
}

type policyPortSpec struct {
	ranges []string
}

func (p *policyPortSpec) UnmarshalYAML(node *yaml.Node) error {
	if node == nil || node.Tag == "!!null" {
		return nil
	}
	var tokens []string
	switch node.Kind {
	case yaml.ScalarNode:
		for _, part := range strings.Split(node.Value, ",") {
			tokens = append(tokens, strings.TrimSpace(part))
		}
	case yaml.SequenceNode:
		for _, item := range node.Content {
			if item.Kind != yaml.ScalarNode {
				return errors.New("ports must be numbers or port ranges")
			}
			for _, part := range strings.Split(item.Value, ",") {
				tokens = append(tokens, strings.TrimSpace(part))
			}
		}
	default:
		return errors.New("ports must be a number, port range or list")
	}
	for _, token := range tokens {
		if token == "" {
			continue
		}
		if err := validatePortRange(token); err != nil {
			return err
		}
		p.ranges = append(p.ranges, token)
	}
	return nil
}

func validatePortRange(token string) error {
	parts := strings.SplitN(strings.TrimSpace(token), "-", 2)
	if len(parts) == 1 {
		value, err := strconv.Atoi(parts[0])
		if err != nil || value < 1 || value > 65535 {
			return fmt.Errorf("invalid port %q", token)
		}
		return nil
	}
	start, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	end, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || start < 1 || end > 65535 || start > end {
		return fmt.Errorf("invalid port range %q", token)
	}
	return nil
}

func validatePolicyRule(r policyRawRule) error {
	action := strings.ToLower(strings.TrimSpace(r.Action))
	if action != "allow" && action != "deny" {
		return errors.New("action must be allow or deny")
	}
	if strings.TrimSpace(r.Domain) != "" {
		return errors.New("domain rules are not supported; use ip, ports and protocols")
	}
	if r.HostLoopback {
		return errors.New("host_loopback rules are not supported; use ip, ports and protocols")
	}
	ip := strings.TrimSpace(r.IP)
	if ip == "" {
		return errors.New("rule requires an ip selector")
	}
	if strings.Contains(ip, "/") {
		prefix, err := netip.ParsePrefix(ip)
		if err != nil {
			return fmt.Errorf("invalid ip prefix %q: %w", ip, err)
		}
		prefix = prefix.Masked()
		if prefix.Addr().IsUnspecified() {
			return errors.New("unspecified or wildcard address is not allowed in a rule; use default")
		}
	} else {
		addr, err := netip.ParseAddr(ip)
		if err != nil {
			return fmt.Errorf("invalid ip address %q: %w", ip, err)
		}
		if addr.IsUnspecified() {
			return errors.New("unspecified or wildcard address is not allowed in a rule; use default")
		}
	}
	if len(r.Ports.ranges) == 0 {
		return errors.New("ports is required")
	}
	if len(r.Protocols) == 0 {
		return errors.New("protocols is required")
	}
	for _, protocol := range r.Protocols {
		switch strings.ToLower(strings.TrimSpace(protocol)) {
		case "tcp", "udp":
		default:
			return fmt.Errorf("unsupported protocol %q (use tcp or udp)", protocol)
		}
	}
	return nil
}

func tidyPolicyYAMLError(err error) string {
	msg := err.Error()
	msg = strings.TrimPrefix(msg, "yaml: unmarshal errors:\n  ")
	msg = strings.ReplaceAll(msg, " not found in type ci.policyFile", " is not a known policy key")
	msg = strings.ReplaceAll(msg, " not found in type ci.policyRawRule", " is not a known rule key")
	msg = strings.ReplaceAll(msg, "yaml: ", "")
	return strings.TrimSpace(msg)
}

// HasPolicyDeclaration reports whether a job declares any egress policy.
func HasPolicyDeclaration(preset, file, definition string) bool {
	return strings.TrimSpace(preset) != "" || strings.TrimSpace(file) != "" || strings.TrimSpace(definition) != ""
}

// ValidatePolicyDeclaration checks a pinned job policy declaration: a preset, an
// inline/document policy, or a named policy file whose definition and digest were
// pinned with the run. A file reference without its pinned document, or a document
// whose digest does not match, is refused so a runner never guesses at policy.
func ValidatePolicyDeclaration(preset, file, definition, sha string) error {
	preset = strings.TrimSpace(preset)
	file = strings.TrimSpace(file)
	sha = strings.TrimSpace(sha)
	if preset != "" {
		if !IsPolicyPreset(preset) {
			return fmt.Errorf("%q is not a policy preset; use %q or %q", preset, PolicyClosed, PolicyOpen)
		}
		if file != "" || definition != "" || sha != "" {
			return errors.New("a preset policy cannot also carry a policy file or document")
		}
		return nil
	}
	if file != "" {
		name, err := PolicyName(file)
		if err != nil {
			return err
		}
		if name != file {
			return fmt.Errorf("%q is not a normalized policy name", file)
		}
		if definition == "" {
			return fmt.Errorf("policy file %q has no pinned document", file)
		}
	}
	if definition == "" {
		if sha != "" {
			return errors.New("a policy digest needs a policy document")
		}
		return nil
	}
	if err := ValidatePolicy("policy", definition); err != nil {
		return err
	}
	want := PolicyDigest(definition)
	if sha != want {
		if sha == "" {
			return errors.New("a pinned policy document needs its sha256 digest")
		}
		return fmt.Errorf("policy digest does not match its document")
	}
	return nil
}

func readPolicyFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("policy %q: %w", path, err)
	}
	return data, nil
}
