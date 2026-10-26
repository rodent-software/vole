package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"

	"github.com/rodent-software/vole/core/lfs"
	"github.com/rodent-software/vole/forge/config"
)

// TestStatusConfigListsEverySetting keeps the read-only configuration view
// honest as the config grows: a new TOML field must be presented somewhere on
// the page, not silently omitted.
func TestStatusConfigListsEverySetting(t *testing.T) {
	t.Parallel()
	v := (&Web{Cfg: &config.Config{}}).statusConfig()
	if v == nil {
		t.Fatal("statusConfig returned nil")
	}
	listed := map[string]bool{}
	for _, group := range v.Groups {
		for _, setting := range group.Settings {
			listed[setting.Key] = true
		}
	}

	typ := reflect.TypeOf(config.Config{})
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		key := strings.Split(field.Tag.Get("toml"), ",")[0]
		if key == "" || key == "-" {
			continue
		}
		if !listed[key] {
			t.Errorf("status configuration does not list %s", key)
		}
	}
}

func TestLFSUsageReadsTheObjectPool(t *testing.T) {
	t.Parallel()
	store := lfs.New(t.TempDir(), 0)
	data := []byte("a build artifact")
	sum := sha256.Sum256(data)
	oid := hex.EncodeToString(sum[:])
	if _, _, err := store.Put("demo", oid, int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}

	view := (&Web{LFS: store}).lfsUsage()
	if view.Disabled || view.Err != "" {
		t.Fatalf("LFS usage = %+v", view)
	}
	if view.Total.Objects != 1 || view.Total.Bytes != int64(len(data)) {
		t.Fatalf("total = %+v", view.Total)
	}
	if view.Other.Objects != 1 || view.Logs.Objects != 0 || view.Artifacts.Objects != 0 {
		t.Fatalf("classification = %+v", view)
	}
}
