package paca

import (
	"context"
	"os"
	"strings"
	"testing"

	"rodent.software/vole/ci/execute"
)

func TestStartMountsReadOnlyShareWithRO(t *testing.T) {
	exec, log := fakePaca(t)
	ctx := context.Background()
	sandbox, err := exec.Start(ctx, execute.Spec{
		Name:  "vole-ro-job",
		Image: "tahoe",
		Work:  execute.Share{Host: t.TempDir(), Path: "/workspace"},
		Shares: []execute.Share{
			{Host: "/tmp/library", Path: "/opt/vole-library", ReadOnly: true},
		},
		Network: "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	sandbox.Stop()
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "--share /tmp/library:opt-vole-library:/opt/vole-library:ro") {
		t.Fatalf("read-only share missing :ro:\n%s", calls)
	}
}
