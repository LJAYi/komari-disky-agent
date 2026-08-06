package sshx

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestRemoteExitIsNotTreatedAsTransportFailure(t *testing.T) {
	if !isRemoteExit(fmt.Errorf("wrapped: %w", &ssh.ExitMissingError{})) {
		t.Fatal("expected missing exit status to be recognized")
	}
}

func TestHostKeyFingerprintIsRequired(t *testing.T) {
	if _, err := hostKeyCallback(Config{}); err == nil {
		t.Fatal("expected missing fingerprint error")
	}
}

func TestHostKeyFingerprintMatch(t *testing.T) {
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := ssh.FingerprintSHA256(key)
	callback, err := hostKeyCallback(Config{HostKeyFingerprint: fingerprint})
	if err != nil {
		t.Fatal(err)
	}
	if err := callback("", nil, key); err != nil {
		t.Fatal(err)
	}
	badCallback, err := hostKeyCallback(Config{HostKeyFingerprint: "SHA256:wrong"})
	if err != nil {
		t.Fatal(err)
	}
	if err := badCallback("", nil, key); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected mismatch, got %v", err)
	}
}
