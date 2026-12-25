package ci

import (
	"reflect"
	"testing"
)

func TestParseGuestsDeduplicatesAndKeepsOrder(t *testing.T) {
	t.Parallel()
	got, err := ParseGuests([]string{"linux/arm64", " linux/amd64 ", "linux/arm64", "macos/arm64"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Guest{
		{Platform: PlatformLinux, Arch: ArchARM64},
		{Platform: PlatformLinux, Arch: ArchAMD64},
		{Platform: PlatformMacOS, Arch: ArchARM64},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseGuests = %+v, want %+v", got, want)
	}
	if strings := GuestStrings(got); !reflect.DeepEqual(strings, []string{"linux/arm64", "linux/amd64", "macos/arm64"}) {
		t.Fatalf("GuestStrings = %v", strings)
	}
	if empty, err := ParseGuests(nil); err != nil || len(empty) != 0 {
		t.Fatalf("ParseGuests(nil) = %v, %v", empty, err)
	}
	if _, err := ParseGuests([]string{"linux/amd64", "bad"}); err == nil {
		t.Fatal("ParseGuests accepted an invalid guest")
	}
	if !(Guest{}).IsZero() || (Guest{Platform: PlatformLinux}).IsZero() || (Guest{Arch: ArchAMD64}).IsZero() {
		t.Fatal("IsZero does not report whether both fields are empty")
	}
	for _, label := range []string{"linux", "macos", "windows", "darwin", "osx", "amd64", "arm64", "aarch64", "x86_64", "x86-64"} {
		if !PlatformLabel(label) {
			t.Errorf("PlatformLabel(%q) = false", label)
		}
	}
	for _, label := range []string{"", "ubuntu-latest", "linux-amd64", "macos-14", "plan9"} {
		if PlatformLabel(label) {
			t.Errorf("PlatformLabel(%q) = true", label)
		}
	}
}
