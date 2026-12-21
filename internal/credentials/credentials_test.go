package credentials

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"
)

// testID — корректный идентификатор (64 строчных hex-символа).
const testID = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"

// Хранение и изоляция копий: Put копирует вход, Get возвращает копию.
func TestMemoryRoundtrip(t *testing.T) {
	m := NewMemory()
	secret := []byte("пароль-тест")
	if err := m.Put(testID, secret); err != nil {
		t.Fatalf("Put: %v", err)
	}
	got, err := m.Get(testID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !bytes.Equal(got, secret) {
		t.Fatal("секрет изменился при хранении")
	}
	secret[0] ^= 0xff // изменение входа не должно затрагивать хранилище
	got[0] ^= 0xff    // изменение результата не должно затрагивать хранилище
	again, err := m.Get(testID)
	if err != nil {
		t.Fatalf("повторный Get: %v", err)
	}
	if !bytes.Equal(again, []byte("пароль-тест")) {
		t.Fatal("хранилище не изолировано от изменений срезов вызывающего кода")
	}
}

// Отсутствующий секрет и идемпотентность Delete.
func TestMemoryNotFound(t *testing.T) {
	m := NewMemory()
	if _, err := m.Get(testID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get отсутствующего: ожидался ErrNotFound, получено %v", err)
	}
	if err := m.Delete(testID); err != nil {
		t.Fatalf("Delete отсутствующего: %v", err)
	}
}

// Перезапись, удаление и Clear.
func TestMemoryDeleteAndClear(t *testing.T) {
	id2 := strings.Repeat("ab", 32)
	m := NewMemory()
	if err := m.Put(testID, []byte("первый")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := m.Put(testID, []byte("второй")); err != nil {
		t.Fatalf("перезапись: %v", err)
	}
	got, _ := m.Get(testID)
	if !bytes.Equal(got, []byte("второй")) {
		t.Fatal("Put не перезаписал секрет")
	}
	if err := m.Put(id2, []byte("второй id")); err != nil {
		t.Fatalf("Put id2: %v", err)
	}
	if err := m.Delete(testID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := m.Get(testID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("после Delete: ожидался ErrNotFound, получено %v", err)
	}
	if _, err := m.Get(id2); err != nil {
		t.Fatalf("Clear не должен затрагивать остальное до вызова: %v", err)
	}
	m.Clear()
	if _, err := m.Get(id2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("после Clear: ожидался ErrNotFound, получено %v", err)
	}
}

// Формат идентификатора: 64 строчных hex-символа.
func TestInvalidID(t *testing.T) {
	bad := []string{
		"",
		"short",
		strings.Repeat("a", idLen-1),
		strings.Repeat("a", idLen+1),
		strings.ToUpper(testID),
		"g" + testID[1:],
		testID[:idLen-1] + "z",
	}
	m := NewMemory()
	for _, id := range bad {
		if err := m.Put(id, []byte("x")); !errors.Is(err, ErrInvalidID) {
			t.Errorf("Put(%q): ожидался ErrInvalidID, получено %v", id, err)
		}
		if _, err := m.Get(id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("Get(%q): ожидался ErrInvalidID, получено %v", id, err)
		}
		if err := m.Delete(id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("Delete(%q): ожидался ErrInvalidID, получено %v", id, err)
		}
	}
}

// Memory используется конкурентно без взаимных помех.
func TestMemoryConcurrent(t *testing.T) {
	m := NewMemory()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 100 {
				id := testID
				if j%2 == 0 {
					id = strings.Repeat("ab", 32)
				}
				_ = m.Put(id, []byte("секрет"))
				_, _ = m.Get(id)
				_ = m.Delete(id)
			}
		}()
	}
	wg.Wait()
	m.Clear()
}
