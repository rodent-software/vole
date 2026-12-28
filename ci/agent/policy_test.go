package agent

import (
	"strings"
	"testing"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/execute"
)

const agentPolicyDoc = "version: 1\ndefault: deny\nrules:\n  - action: allow\n    ip: 10.0.0.0/8\n    ports: [443]\n    protocols: [tcp]\n"

func TestNewRunnerBoxValidatesAdminPolicy(t *testing.T) {
	fakePaca(t, "#!/bin/sh\nexit 0\n")
	dir := t.TempDir()
	if _, err := newRunnerBox(Options{Network: ci.NetworkBridge, Policies: []string{"closed"}}, dir); err != nil {
		t.Fatalf("valid runner policy refused: %v", err)
	}
	if _, err := newRunnerBox(Options{Network: ci.NetworkNone, Policies: []string{"closed"}}, dir); err == nil || !strings.Contains(err.Error(), "--network bridge") {
		t.Fatalf("policy without bridge = %v", err)
	}
	if _, err := newRunnerBox(Options{Network: ci.NetworkBridge, Policies: []string{dir + "/missing.yaml"}}, dir); err == nil {
		t.Fatal("missing policy file was accepted")
	}
}

func TestPoliciesForLayersJobAndAdminPolicies(t *testing.T) {
	t.Parallel()
	box := runnerBox{
		cfg:  boxConfig{Network: ci.NetworkBridge, Policies: []string{"closed"}},
		caps: execute.Capabilities{Backend: "paca", Network: true, Policy: true},
	}
	job := &runnerJob{
		ID: "r1", Network: ci.NetworkBridge,
		PolicyDefinition: agentPolicyDoc,
		PolicySHA:        ci.PolicyDigest(agentPolicyDoc),
	}
	layers, err := box.policiesFor(job, ci.NetworkBridge)
	if err != nil {
		t.Fatal(err)
	}
	if len(layers) != 2 || layers[0].Source != "closed" || layers[1].Document != agentPolicyDoc {
		t.Fatalf("layers = %+v", layers)
	}
	if desc := box.policyDescription(job); !strings.Contains(desc, "runner:closed") || !strings.Contains(desc, "job:inline") {
		t.Fatalf("description = %q", desc)
	}

	// A policy job cannot run on network: none.
	if _, err := box.policiesFor(job, ci.NetworkNone); err == nil {
		t.Fatal("policy job on network none was accepted")
	}

	// A runner that cannot enforce policy refuses the declaration instead of
	// falling back to unrestricted NAT.
	weak := box
	weak.caps.Policy = false
	if _, err := weak.policiesFor(job, ci.NetworkBridge); err == nil || !strings.Contains(err.Error(), "cannot enforce") {
		t.Fatalf("weak runner = %v", err)
	}
	if weak.capabilityPolicy() {
		t.Fatal("a runner without policy capability advertised it")
	}

	// No policies keeps the pre-policy behavior: no --policy layers at all.
	plain := runnerBox{caps: execute.Capabilities{Backend: "paca", Network: true, Policy: true}}
	layers, err = plain.policiesFor(&runnerJob{ID: "r2", Network: ci.NetworkBridge}, ci.NetworkBridge)
	if err != nil || len(layers) != 0 {
		t.Fatalf("plain layers = %+v, %v", layers, err)
	}
	// Admin layers are omitted on a none-network job: there is no network to filter.
	layers, err = box.policiesFor(&runnerJob{ID: "r3", Network: ci.NetworkNone}, ci.NetworkNone)
	if err != nil || len(layers) != 0 {
		t.Fatalf("none layers = %+v, %v", layers, err)
	}
}

func TestValidateJobRejectsInvalidPolicy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(*runnerJob)
		want   string
	}{
		{"unknown preset", func(j *runnerJob) { j.Policy = "allow-all" }, "preset"},
		{"file without pinned document", func(j *runnerJob) { j.PolicyFile = "mirror" }, "pinned document"},
		{"invalid document", func(j *runnerJob) {
			j.PolicyDefinition = "version: 1\ndefault: maybe\n"
			j.PolicySHA = ci.PolicyDigest(j.PolicyDefinition)
		}, "default"},
		{"wrong digest", func(j *runnerJob) {
			j.PolicyDefinition = agentPolicyDoc
			j.PolicySHA = strings.Repeat("ab", 32)
		}, "digest"},
		{"policy with network none", func(j *runnerJob) {
			j.Network = ci.NetworkNone
			j.Policy = "closed"
		}, "network bridge"},
	}
	for _, tc := range cases {
		job := goodJob(t)
		tc.mutate(job)
		err := validateJob(job)
		if err == nil {
			t.Fatalf("%s: accepted", tc.name)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: error = %v, want %q", tc.name, err, tc.want)
		}
	}
	job := goodJob(t)
	job.Policy = "closed"
	job.Network = ci.NetworkBridge
	if err := validateJob(job); err != nil {
		t.Fatalf("valid policy job refused: %v", err)
	}
}
