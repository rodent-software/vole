package agent

import (
	"testing"
)

func TestContainerOptionsRequireRuntime(t *testing.T) {
	if _, err := containerOptions(Options{ContainerRuntime: "definitely-not-a-runtime"}, "/tmp/cache"); err == nil {
		t.Fatal("an unknown container runtime was accepted")
	}
}
