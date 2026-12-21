package main

import (
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"termflock/internal/library"
)

// Library exposes only profile operations to Wails. A missing or locked
// database must not prevent a one-off SSH connection.
type Library struct {
	mu    sync.Mutex
	store *library.Store
}

func (l *Library) Apply(req library.Request) (library.Snapshot, error) {
	store, err := l.open()
	if err != nil {
		return library.Snapshot{}, err
	}
	return store.Apply(req)
}

func (l *Library) open() (*library.Store, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.store == nil {
		dir, err := os.UserConfigDir()
		if err != nil {
			return nil, errors.New("не найден каталог настроек пользователя")
		}
		store, err := library.Open(filepath.Join(dir, "TermFlock", "connections.db"))
		if err != nil {
			return nil, errors.New("не удалось открыть базу подключений TermFlock")
		}
		l.store = store
	}
	return l.store, nil
}

// Credentials travel in binary stream frames, not in Wails RPC parameters.
func (l *Library) saveProfile(c *application.StreamConn) {
	defer c.Close()
	var body struct {
		Profile library.Profile
		Change  library.SecretChange
	}
	if err := c.ReceiveJSON(&body); err != nil {
		return
	}
	snapshot, err := l.Apply(library.Request{
		Action: library.ActionSaveProfile, Profile: body.Profile, Change: body.Change,
	})
	body.Change = library.SecretChange{}
	if err != nil {
		_ = c.SendJSON(map[string]string{"error": err.Error()})
		return
	}
	_ = c.SendJSON(snapshot)
}

func (l *Library) ServiceShutdown() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.store == nil {
		return nil
	}
	return l.store.Close()
}
