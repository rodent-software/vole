// Package signing manages the instance's ed25519 identity. Phase 1 only needs to
// create and persist it; metadata signing and commit verification land in
// Phase 7, but generating it at first boot means every instance has a stable
// key from the day it is created rather than from the day it is needed.
package signing

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const pemType = "VOLE INSTANCE KEY"

type Key struct {
	Private ed25519.PrivateKey
	Public  ed25519.PublicKey
	Path    string
	Created time.Time
}

// LoadOrCreate reads the instance key, generating it if absent. The file is
// written with 0600 and never logged.
func LoadOrCreate(path string) (*Key, error) {
	if data, err := os.ReadFile(path); err == nil {
		blk, _ := pem.Decode(data)
		if blk == nil || blk.Type != pemType {
			return nil, fmt.Errorf("%s: not a Vole instance key", path)
		}
		if len(blk.Bytes) != ed25519.PrivateKeySize {
			return nil, fmt.Errorf("%s: malformed instance key", path)
		}
		priv := ed25519.PrivateKey(blk.Bytes)
		return &Key{Private: priv, Public: priv.Public().(ed25519.PublicKey), Path: path, Created: fileTime(path)}, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	blk := pem.EncodeToMemory(&pem.Block{Type: pemType, Bytes: priv})
	if err := os.WriteFile(path, blk, 0o600); err != nil {
		return nil, err
	}
	return &Key{Private: priv, Public: pub, Path: path, Created: time.Now().UTC()}, nil
}

func (k *Key) Fingerprint() string {
	sum := sha256.Sum256(k.Public)
	return hex.EncodeToString(sum[:])[:32]
}

func (k *Key) Sign(msg []byte) []byte { return ed25519.Sign(k.Private, msg) }

func Verify(pub ed25519.PublicKey, msg, sig []byte) bool {
	return ed25519.Verify(pub, msg, sig)
}

func fileTime(p string) time.Time {
	st, err := os.Stat(p)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime().UTC()
}
