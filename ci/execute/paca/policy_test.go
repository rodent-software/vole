package paca

import (
	"context"
	"os"
	"strings"
	"testing"

	"rodent.software/vole/ci/execute"
)

const pacaPolicyDoc = `version: 1
default: deny
rules:
  - id: allow-lab
    action: allow
    ip: 203.0.113.0/24
    ports: [443]
    protocols: [tcp]
`

func TestCapabilitiesAdvertisePolicy(t *testing.T) {
	exec, _ := fakePaca(t)
	if !exec.Capabilities().Policy {
		t.Fatal("paca executor did not advertise egress policy support")
	}
}

func TestStartPassesPolicyLayers(t *testing.T) {
	exec, log := fakePaca(t)
	ctx := context.Background()
	sb, err := exec.Start(ctx, execute.Spec{
		Name:    "vole-policy-job",
		Image:   "linux-base",
		Work:    execute.Share{Host: "/tmp/work", Path: "/workspace"},
		Network: "bridge",
		Policies: []execute.PolicyLayer{
			{Source: "closed"},
			{Document: pacaPolicyDoc},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sb.Stop()
	calls := readCalls(t, log)
	for _, want := range []string{
		"--network nat",
		"--policy closed",
		"--policy /",
		"policy-2.yaml",
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("calls:\n%s\nmissing %q", calls, want)
		}
	}
}

func TestStartRefusesPolicyWithoutNetwork(t *testing.T) {
	exec, log := fakePaca(t)
	_, err := exec.Start(context.Background(), execute.Spec{
		Name:     "vole-policy-none",
		Image:    "linux-base",
		Work:     execute.Share{Host: "/tmp/work", Path: "/workspace"},
		Network:  "none",
		Policies: []execute.PolicyLayer{{Source: "closed"}},
	})
	if err == nil || !strings.Contains(err.Error(), "requires network bridge") {
		t.Fatalf("error = %v, want a policy/network refusal", err)
	}
	if data, err := os.ReadFile(log); err == nil && strings.Contains(string(data), "create ") {
		t.Fatalf("paca create ran with a policy on a none network:\n%s", data)
	}
}

func TestStartValidatesPolicyAndSurfacesPacaError(t *testing.T) {
	exec, log := fakePaca(t)
	// Invalid inline document is refused before Paca is invoked.
	_, err := exec.Start(context.Background(), execute.Spec{
		Name:     "vole-bad-policy",
		Image:    "linux-base",
		Work:     execute.Share{Host: "/tmp/work", Path: "/workspace"},
		Network:  "bridge",
		Policies: []execute.PolicyLayer{{Document: "version: 1\ndefault: maybe\n"}},
	})
	if err == nil || !strings.Contains(err.Error(), "default must be allow or deny") {
		t.Fatalf("invalid policy error = %v", err)
	}
	if data, err := os.ReadFile(log); err == nil && strings.Contains(string(data), "create ") {
		t.Fatalf("Paca was invoked with an invalid policy:\n%s", data)
	}

	// Paca's own policy load/validation error is returned to the caller.
	t.Setenv("PACA_TEST_CREATE_EXIT", "1")
	t.Setenv("PACA_TEST_CREATE_STDERR", "policy closed: invalid rule")
	_, err = exec.Start(context.Background(), execute.Spec{
		Name:     "vole-policy-error",
		Image:    "linux-base",
		Work:     execute.Share{Host: "/tmp/work", Path: "/workspace"},
		Network:  "bridge",
		Policies: []execute.PolicyLayer{{Source: "closed"}},
	})
	if err == nil || !strings.Contains(err.Error(), "policy closed: invalid rule") {
		t.Fatalf("Paca policy error was not surfaced: %v", err)
	}
}

func TestPolicyDocumentScratchFileIsRemoved(t *testing.T) {
	exec, log := fakePaca(t)
	_, err := exec.Start(context.Background(), execute.Spec{
		Name:     "vole-policy-cleanup",
		Image:    "linux-base",
		Work:     execute.Share{Host: "/tmp/work", Path: "/workspace"},
		Network:  "bridge",
		Policies: []execute.PolicyLayer{{Document: pacaPolicyDoc}},
	})
	if err != nil {
		t.Fatal(err)
	}
	calls := readCalls(t, log)
	var path string
	for _, field := range strings.Fields(calls) {
		if strings.HasSuffix(field, "policy-1.yaml") {
			path = field
			break
		}
	}
	if path == "" {
		t.Fatalf("create calls did not pass a scratch policy file:\n%s", calls)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("scratch policy file %s still exists after create: %v", path, err)
	}
}
