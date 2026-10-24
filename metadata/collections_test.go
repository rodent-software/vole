package metadata

import (
	"reflect"
	"testing"
)

func TestNormalizeLabels(t *testing.T) {
	got := NormalizeLabels([]string{"bug,ui", " perf ", ""})
	want := []string{"bug", "perf", "ui"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("labels = %v, want %v", got, want)
	}
}
