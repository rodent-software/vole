package agent

import "testing"

// The reserve is the only bound a job tree has: it is a host bind mount, so the
// runtime cannot quota it. What the runner promises is that it notices before the
// machine fills, and this is the comparison that decides it.
func TestDiskLowComparesFreeSpaceWithTheReserve(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	free, err := freeBytes(dir)
	if err != nil {
		t.Fatal(err)
	}
	if free <= 0 {
		t.Fatalf("freeBytes(%q) = %d, want a positive count", dir, free)
	}

	if _, low, err := diskLow(dir, free/4); err != nil || low {
		t.Fatalf("diskLow with a reserve below the free space = %v, %v; want not low", low, err)
	}
	// A reserve larger than the filesystem is low, which is the state a full runner
	// reaches: the numbers are compared, not guessed.
	if _, low, err := diskLow(dir, free+(1<<40)); err != nil || !low {
		t.Fatalf("diskLow with a reserve above the free space = %v, %v; want low", low, err)
	}
	// Zero disables the check, for a runner whose --dir is on its own sized filesystem.
	if _, low, err := diskLow(dir, 0); err != nil || low {
		t.Fatalf("diskLow with the reserve off = %v, %v; want not low", low, err)
	}
}
