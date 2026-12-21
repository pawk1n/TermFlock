package sshterm

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// testKey генерирует свежий ed25519-ключ без сети.
func testKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	raw, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// trustRecorder считает вызовы и проверяет переданные алгоритм и отпечаток.
func trustRecorder(t *testing.T, key ssh.PublicKey, calls *int) func(algorithm, fingerprint string) (bool, error) {
	t.Helper()
	return func(alg, fp string) (bool, error) {
		*calls++
		if alg != key.Type() || fp != ssh.FingerprintSHA256(key) {
			t.Errorf("подтверждение получило %s %s, ожидался %s", alg, fp, ssh.FingerprintSHA256(key))
		}
		return true, nil
	}
}

// Неизвестный ключ запрашивает доверие, сохраняется и больше не спрашивается.
func TestTrustSavesKeyForReuse(t *testing.T) {
	appFile := filepath.Join(t.TempDir(), "known_hosts")
	key := testKey(t)
	remote := &net.TCPAddr{}

	calls := 0
	c, err := newHostKeyChecker("", appFile, trustRecorder(t, key, &calls))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.check("srv:22", remote, key); err != nil {
		t.Fatalf("первое подключение: %v", err)
	}
	if calls != 1 {
		t.Fatalf("подтверждение запрошено %d раз, ожидался 1", calls)
	}

	c2, err := newHostKeyChecker("", appFile, trustRecorder(t, key, &calls))
	if err != nil {
		t.Fatal(err)
	}
	if err := c2.check("srv:22", remote, key); err != nil {
		t.Fatalf("повторное подключение: %v", err)
	}
	if calls != 1 {
		t.Fatalf("сохранённый ключ снова запросил подтверждение (%d)", calls)
	}
}

// Изменённый ключ — отказ без предложения подтвердить.
func TestChangedKeyRefusesWithoutPrompt(t *testing.T) {
	appFile := filepath.Join(t.TempDir(), "known_hosts")
	known, presented := testKey(t), testKey(t)
	remote := &net.TCPAddr{}

	c, err := newHostKeyChecker("", appFile, trustRecorder(t, known, new(int)))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.check("srv:2222", remote, known); err != nil {
		t.Fatal(err)
	}

	calls := 0
	c2, err := newHostKeyChecker("", appFile, trustRecorder(t, presented, &calls))
	if err != nil {
		t.Fatal(err)
	}
	err = c2.check("srv:2222", remote, presented)
	if !errors.Is(err, ErrHostKeyChanged) {
		t.Fatalf("ожидали ErrHostKeyChanged, получили %v", err)
	}
	if calls != 0 {
		t.Fatal("изменённый ключ не должен предлагаться к подтверждению")
	}
}

func TestOtherTabConfirmedDifferentKeyWhilePromptOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "known_hosts")
	first, second := testKey(t), testKey(t)
	checker, err := newHostKeyChecker("", path, func(_, _ string) (bool, error) {
		return true, appendKnownKey(path, "srv:22", first)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := checker.check("srv:22", &net.TCPAddr{}, second); !errors.Is(err, ErrHostKeyChanged) {
		t.Fatalf("conflicting key accepted: %v", err)
	}
}

// Отозванный ключ (@revoked) — отказ в любом случае.
func TestRevokedKeyRefuses(t *testing.T) {
	appFile := filepath.Join(t.TempDir(), "known_hosts")
	key := testKey(t)
	line := "@revoked " + knownhosts.Line([]string{"srv"}, key) + "\n"
	if err := os.WriteFile(appFile, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}

	c, err := newHostKeyChecker("", appFile, trustRecorder(t, key, new(int)))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.check("srv:22", &net.TCPAddr{}, key); !errors.Is(err, ErrHostKeyRevoked) {
		t.Fatalf("ожидали ErrHostKeyRevoked, получили %v", err)
	}
}
