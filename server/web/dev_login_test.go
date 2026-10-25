package web

import (
	"net/http/httptest"
	"testing"

	"github.com/rodent-software/vole/forge/config"
	"github.com/rodent-software/vole/forge/identity"
)

func TestDevLoginRefusesANonLoopbackListener(t *testing.T) {
	w := &Web{}
	err := w.enableDevLogin(&config.Config{HTTPAddr: "0.0.0.0:8080", DevLogin: "keenan"})
	if err == nil {
		t.Fatal("dev_login accepted a listener that is not loopback")
	}
}

func TestDevLoginRequestOnlyFromLoopback(t *testing.T) {
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080/", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	if (&Web{}).devLoginRequest(r) {
		t.Fatal("dev login applied without a configured account")
	}
	w := &Web{devAccount: &identity.Account{Name: "keenan", Status: "active"}}
	if !w.devLoginRequest(r) {
		t.Fatal("dev login did not apply to a loopback host")
	}
	// A loopback proxy must not inherit a development session for a public name.
	r.Host = "forge.example.com"
	if w.devLoginRequest(r) {
		t.Fatal("dev login applied to a non-loopback Host through a local proxy")
	}
}
