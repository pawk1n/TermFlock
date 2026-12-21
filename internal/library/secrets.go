package library

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"

	"termflock/internal/credentials"
	"termflock/internal/sshterm"
)

// SecretChange is supplied out of band, never as part of a profile or snapshot.
// Empty scope preserves an existing secret only for an unchanged target.
type SecretChange struct {
	Scope string
	Value string
}

type reference struct {
	target string
	nonce  string
	scope  string
}

func target(p Profile) string {
	return fmt.Sprintf("%d:%q:%d:%q:%q:%q", p.ID, p.Host, p.Port, p.User, p.Auth, p.KeyPath)
}

func (r reference) key() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(r.nonce+":"+r.target)))
}

type querier interface {
	QueryRow(string, ...any) *sql.Row
}

func readRef(q querier, id int64) (reference, error) {
	p := Profile{ID: id}
	var r reference
	err := q.QueryRow(`SELECT host,port,user,auth,key_path,COALESCE(nonce,''),COALESCE(scope,'')
		FROM profiles LEFT JOIN profile_secrets ON profile_id=id WHERE id=?`, id).
		Scan(&p.Host, &p.Port, &p.User, &p.Auth, &p.KeyPath, &r.nonce, &r.scope)
	if err != nil {
		return reference{}, errors.New("не удалось прочитать параметры сервера")
	}
	r.target = target(p)
	return r, nil
}

func (s *Store) vault(scope string) credentials.CredentialStore {
	if scope == "device" {
		return s.device
	}
	return s.memory
}

// Each replacement uses a fresh key. Never overwrite a working credential
// before the new reference is committed, or pass plaintext to SQLite.
func (s *Store) commitSecret(tx *sql.Tx, p Profile, old reference, change SecretChange) error {
	if change.Scope == "" && (old.nonce == "" || old.target == target(p)) {
		return tx.Commit()
	}
	var next reference
	switch change.Scope {
	case "", "forget":
		if _, err := tx.Exec(`DELETE FROM profile_secrets WHERE profile_id=?`, p.ID); err != nil {
			return fmt.Errorf("не удалось убрать привязку пароля: %w", err)
		}
	case "session", "device":
		if change.Value == "" || (p.Auth != AuthPassword && p.Auth != AuthKey) {
			return errors.New("для сохранения нужен пароль или парольная фраза")
		}
		next = reference{target: target(p), nonce: rand.Text(), scope: change.Scope}
		if next.scope == "session" {
			next.scope = s.session
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO profile_secrets(profile_id,nonce,scope)
			VALUES(?,?,?)`, p.ID, next.nonce, next.scope); err != nil {
			return fmt.Errorf("не удалось записать привязку пароля: %w", err)
		}
		secret := []byte(change.Value)
		err := s.vault(next.scope).Put(next.key(), secret)
		clear(secret)
		if err != nil {
			return fmt.Errorf("не удалось сохранить пароль: %w", err)
		}
	default:
		return errors.New("неизвестный режим хранения пароля")
	}
	if err := tx.Commit(); err != nil {
		if next.nonce != "" {
			err = errors.Join(err, s.vault(next.scope).Delete(next.key()))
		}
		return fmt.Errorf("не удалось сохранить изменения: %w", err)
	}
	if old.nonce != "" {
		if err := s.vault(old.scope).Delete(old.key()); err != nil {
			s.warning = "Привязка удалена, но старый пароль не удалось удалить из хранилища Windows."
		}
	}
	return nil
}

func connectionProfile(id int64, cfg sshterm.Config) Profile {
	return Profile{ID: id, Name: cfg.Host, Host: cfg.Host, Port: cfg.Port,
		User: cfg.User, Auth: cfg.Auth, KeyPath: cfg.KeyPath, MFA: cfg.MFA}
}

// Lookup is called only from a verified SSH handshake. Never bind this method to Wails.
func (s *Store) Lookup(id int64, cfg sshterm.Config) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := readRef(s.db, id)
	if err != nil || r.target != target(connectionProfile(id, cfg)) || r.nonce == "" {
		return "", credentials.ErrNotFound
	}
	if r.scope != "device" && r.scope != s.session {
		return "", credentials.ErrNotFound
	}
	value, err := s.vault(r.scope).Get(r.key())
	defer clear(value)
	if err != nil {
		return "", err
	}
	return string(value), nil
}

// Remember is used after successful login. Do not overwrite profile edits
// made while the SSH server was waiting for a response.
func (s *Store) Remember(id int64, cfg sshterm.Config, change SecretChange) (int64, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.warning = ""
	p := connectionProfile(id, cfg)
	if id == 0 {
		err := s.saveProfile(&p, change)
		return p.ID, s.warning, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return id, "", err
	}
	defer tx.Rollback()
	old, err := readRef(tx, id)
	if err != nil || old.target != target(p) {
		return id, "", errors.New("данные профиля изменились")
	}
	err = s.commitSecret(tx, p, old, change)
	return id, s.warning, err
}
