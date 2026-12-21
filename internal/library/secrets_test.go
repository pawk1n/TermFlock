package library

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"termflock/internal/credentials"
	"termflock/internal/sshterm"
)

type offlineVault struct{ credentials.CredentialStore }

func (offlineVault) Put(string, []byte) error { return credentials.ErrUnavailable }

func TestFailedReplacementKeepsOriginal(t *testing.T) {
	s := open(t)
	vault := credentials.NewMemory()
	s.device = vault
	cfg := sshterm.Config{Host: "test.local", Port: 22, User: "qa", Auth: AuthPassword}
	original := SecretChange{Scope: "device", Value: "first-test-only"}
	id, _, err := s.Remember(0, cfg, original)
	if err != nil {
		t.Fatal(err)
	}
	s.device = offlineVault{vault}
	if _, _, err := s.Remember(id, cfg, SecretChange{Scope: "device", Value: "replacement"}); err == nil {
		t.Fatal("expected storage failure")
	}
	if got, err := s.Lookup(id, cfg); err != nil || got != original.Value {
		t.Fatal("lost original credential on failed replacement")
	}
	p := connectionProfile(id, cfg)
	apply(t, s, Request{Action: ActionSaveProfile, Profile: p, Change: SecretChange{Scope: "forget"}})
	if _, err := s.Lookup(id, cfg); !errors.Is(err, credentials.ErrNotFound) {
		t.Fatal("forgotten credential still linked")
	}
}

func TestSecretLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.db")
	vault := credentials.NewMemory()
	connect := func() *Store {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		s.device = vault
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := connect()
	cfg := sshterm.Config{Host: "test.local", Port: 22, User: "qa", Auth: AuthPassword}
	change := SecretChange{Scope: "device", Value: "temporary-unique-test-only-934"}
	id, _, err := s.Remember(0, cfg, change)
	if err != nil {
		t.Fatal(err)
	}
	snap := apply(t, s, Request{Action: ActionList})
	js, err := json.Marshal(snap)
	if err != nil || bytes.Contains(js, []byte(change.Value)) || snap.Profiles[0].Saved != "device" {
		t.Fatal("invalid public snapshot")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := os.ReadFile(path)
	if err != nil || bytes.Contains(db, []byte(change.Value)) {
		t.Fatal("unexpected database contents")
	}
	s = connect()
	folder := apply(t, s, Request{Action: ActionSaveFolder, Folder: Folder{Name: "Test"}}).Folders[0]
	apply(t, s, Request{Action: "moveProfile", ID: id, FolderID: folder.ID})
	if value, err := s.Lookup(id, cfg); err != nil || value != change.Value {
		t.Fatal("credential not preserved after reopen/move")
	}
	other := cfg
	other.User = "another"
	if _, err := s.Lookup(id, other); !errors.Is(err, credentials.ErrNotFound) {
		t.Fatal("wrong account accepted")
	}
	ref, err := readRef(s.db, id)
	if err != nil {
		t.Fatal(err)
	}
	p := snap.Profiles[0]
	p.Host = "new.local"
	apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	if _, err := vault.Get(ref.key()); !errors.Is(err, credentials.ErrNotFound) {
		t.Fatal("stale secret after target change")
	}
	if _, _, err := s.Remember(id, cfg, change); err == nil {
		t.Fatal("stale tab overwrote edited profile")
	}
	cfg.Host = p.Host
	change.Scope = "session"
	if _, _, err := s.Remember(id, cfg, change); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup(id, cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = connect()
	if _, err := s.Lookup(id, cfg); !errors.Is(err, credentials.ErrNotFound) {
		t.Fatal("session secret survived shutdown")
	}
}
