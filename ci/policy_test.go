package ci

import (
	"strings"
	"testing"
)

const validPolicyDoc = `version: 1
default: deny
rules:
  - id: internal-mirror
    action: allow
    ip: 10.20.0.0/16
    ports: [443, 80]
    protocols: [tcp]
`

func TestValidatePolicyAcceptsAndRefuses(t *testing.T) {
	t.Parallel()
	if err := ValidatePolicy("policy", validPolicyDoc); err != nil {
		t.Fatalf("valid policy refused: %v", err)
	}
	if err := ValidatePolicy("policy", `{"version":1,"default":"deny","rules":[{"action":"allow","ip":"203.0.113.10","ports":443,"protocols":["tcp"]}]}`); err != nil {
		t.Fatalf("JSON policy refused: %v", err)
	}
	for _, tc := range []struct {
		name string
		doc  string
		want string
	}{
		{"bad default", "version: 1\ndefault: maybe\n", "default"},
		{"bad version", "version: 2\ndefault: deny\n", "version"},
		{"rule bad action", "version: 1\ndefault: deny\nrules:\n  - action: permit\n    ip: 10.0.0.1\n    ports: [80]\n    protocols: [tcp]\n", "action"},
		{"rule missing ip", "version: 1\ndefault: deny\nrules:\n  - action: allow\n    ports: [80]\n    protocols: [tcp]\n", "ip"},
		{"rule wildcard", "version: 1\ndefault: deny\nrules:\n  - action: allow\n    ip: 0.0.0.0/0\n    ports: [80]\n    protocols: [tcp]\n", "wildcard"},
		{"rule missing ports", "version: 1\ndefault: deny\nrules:\n  - action: allow\n    ip: 10.0.0.1\n    protocols: [tcp]\n", "ports"},
		{"rule missing protocols", "version: 1\ndefault: deny\nrules:\n  - action: allow\n    ip: 10.0.0.1\n    ports: [80]\n", "protocols"},
		{"rule domain", "version: 1\ndefault: deny\nrules:\n  - action: allow\n    domain: example.com\n    ports: [443]\n    protocols: [tcp]\n", "domain"},
		{"rule host loopback", "version: 1\ndefault: deny\nrules:\n  - action: allow\n    host_loopback: true\n    ports: [443]\n    protocols: [tcp]\n", "host_loopback"},
		{"duplicate rule id", "version: 1\ndefault: deny\nrules:\n  - id: x\n    action: allow\n    ip: 10.0.0.1\n    ports: [80]\n    protocols: [tcp]\n  - id: x\n    action: allow\n    ip: 10.0.0.2\n    ports: [80]\n    protocols: [tcp]\n", "duplicate"},
		{"unknown key", "version: 1\ndefault: deny\nallow_everything: true\n", "allow_everything"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePolicy("policy", tc.doc)
			if err == nil {
				t.Fatalf("invalid policy was accepted:\n%s", tc.doc)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want %q", err, tc.want)
			}
		})
	}
}

func TestJobPolicySyntaxAndValidation(t *testing.T) {
	t.Parallel()
	base := `version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
`
	// Inline default-deny policy with explicit allow rules, and bridge implied.
	wf, problems := Parse("ci.yaml", base+`    policy:
      version: 1
      default: deny
      rules:
        - action: allow
          ip: 10.20.0.0/16
          ports: [443]
          protocols: [tcp]
    steps:
      - run: true
`)
	if len(problems) > 0 {
		t.Fatalf("inline policy problems: %v", problems)
	}
	job := wf.Jobs[0]
	if job.Network != NetworkBridge {
		t.Fatalf("policy did not imply bridge network: %q", job.Network)
	}
	if job.PolicyDefinition == "" || job.PolicySHA != PolicyDigest(job.PolicyDefinition) {
		t.Fatalf("inline policy was not pinned: %+v", job)
	}

	// Preset.
	wf, problems = Parse("ci.yaml", base+"    policy: closed\n    steps:\n      - run: true\n")
	if len(problems) > 0 || wf.Jobs[0].Policy != PolicyClosed || wf.Jobs[0].Network != NetworkBridge {
		t.Fatalf("preset policy = %+v, problems %v", wf.Jobs[0], problems)
	}

	// File reference, including the egress-policy alias.
	wf, problems = Parse("ci.yaml", base+"    policy-file: allow-mirror\n    steps:\n      - run: true\n")
	if len(problems) > 0 || wf.Jobs[0].PolicyFile != "allow-mirror" {
		t.Fatalf("policy-file = %+v, problems %v", wf.Jobs[0], problems)
	}
	wf, problems = Parse("ci.yaml", base+"    egress-policy: .vole/policies/allow-mirror.yaml\n    steps:\n      - run: true\n")
	if len(problems) > 0 || wf.Jobs[0].PolicyFile != "allow-mirror" {
		t.Fatalf("egress-policy alias = %+v, problems %v", wf.Jobs[0], problems)
	}

	// A policy cannot be combined with network: none.
	_, problems = Parse("ci.yaml", base+"    network: none\n    policy: closed\n    steps:\n      - run: true\n")
	if len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), "policy") {
		t.Fatalf("policy with network none accepted: %v", problems)
	}

	// Invalid inline policy fails validation at parse time.
	_, problems = Parse("ci.yaml", base+`    policy:
      version: 1
      default: deny
      rules:
        - action: allow
          domain: example.com
          ports: [443]
          protocols: [tcp]
    steps:
      - run: true
`)
	if len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), "domain") {
		t.Fatalf("invalid inline policy accepted: %v", problems)
	}
}

func TestCheckWithPoliciesResolvesFiles(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		".vole/workflows/ci.yaml": `version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    policy-file: allow-mirror
    steps:
      - run: true
`,
	}
	images := map[string]string{
		".vole/images/verify.yaml": "version: v1alpha3\nname: verify\nbootstrap: ubuntu-24.04.5-amd64\nbuild:\n  steps:\n    - run: true\n",
	}
	policies := map[string]string{
		".vole/policies/allow-mirror.yaml": validPolicyDoc,
	}
	wfs, problems := CheckWithPolicies(files, images, policies)
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	job := wfs[0].Jobs[0]
	if job.PolicyFile != "allow-mirror" || job.PolicyDefinition != validPolicyDoc || job.PolicySHA != PolicyDigest(validPolicyDoc) {
		t.Fatalf("policy was not pinned from file: %+v", job)
	}

	// Missing policy file is a validation problem naming the expected path.
	_, problems = CheckWithPolicies(files, images, nil)
	if len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), ".vole/policies/allow-mirror.yaml") {
		t.Fatalf("missing policy file accepted: %v", problems)
	}

	// A broken policy file fails even when no workflow references it.
	badFiles := map[string]string{".vole/workflows/other.yaml": "version: 1\njobs:\n  b:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: true\n"}
	badPolicies := map[string]string{".vole/policies/bad.yaml": "version: 1\ndefault: maybe\n"}
	_, problems = CheckWithPolicies(badFiles, images, badPolicies)
	if len(problems) == 0 || !strings.Contains(strings.Join(problems, " "), "bad.yaml") {
		t.Fatalf("broken policy file accepted: %v", problems)
	}

	// An invalid policy file that is referenced is reported as the file problem,
	// not a second misleading missing-policy error.
	filesRefBad := map[string]string{
		".vole/workflows/ci.yaml": strings.ReplaceAll(files[".vole/workflows/ci.yaml"], "allow-mirror", "bad"),
	}
	_, problems = CheckWithPolicies(filesRefBad, images, badPolicies)
	if len(problems) != 1 || !strings.Contains(problems[0], "default must be allow or deny") {
		t.Fatalf("invalid referenced policy problems = %v, want one parse error", problems)
	}
}
