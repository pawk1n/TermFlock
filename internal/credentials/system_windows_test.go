//go:build windows && !portable

package credentials

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"testing"
)

// Roundtrip системного хранилища на случайном тестовом идентификаторе со
// временным значением. Пользовательские секреты не затрагиваются: id
// генерируется заново для каждого запуска, запись удаляется по завершении.
// Если хранилище недоступно (например, в служебном сеансе), тест
// пропускается.
func TestSystemRoundtrip(t *testing.T) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatalf("rand: %v", err)
	}
	id := hex.EncodeToString(raw[:])
	store := NewSystem()

	if _, err := store.Get(id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get до записи: ожидался ErrNotFound, получено %v", err)
	}
	if err := store.Put(id, []byte("termflock-test")); err != nil {
		t.Skipf("системное хранилище недоступно: %v", err)
	}
	t.Cleanup(func() { _ = store.Delete(id) })

	got, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !bytes.Equal(got, []byte("termflock-test")) {
		t.Fatal("секрет изменился при хранении")
	}
	if err := store.Put(id, []byte("termflock-test-2")); err != nil {
		t.Fatalf("перезапись: %v", err)
	}
	if got, err = store.Get(id); err != nil || !bytes.Equal(got, []byte("termflock-test-2")) {
		t.Fatalf("Put не перезаписал секрет: %v %q", err, got)
	}

	if err := store.Delete(id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := store.Delete(id); err != nil {
		t.Fatalf("повторный Delete должен быть идемпотентен: %v", err)
	}
	if _, err := store.Get(id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("после Delete: ожидался ErrNotFound, получено %v", err)
	}
}
