// Package credentials хранит секреты SSH-подключений TermFlock.
// Системное хранилище (NewSystem) на Windows — Windows Credential Manager,
// вне Windows системное хранилище недоступно и небезопасных замен не
// предоставляется. Memory — хранилище расшифрованных секретов в памяти
// процесса на время работы приложения.
//
// Идентификатор секрета — ровно 64 строчных шестнадцатеричных символа
// (hex sha256), в системное хранилище он попадает в целевом имени
// TermFlock/SSH/<id>. Перечисление секретов не используется, сами секреты
// не попадают в тексты ошибок и логи.
package credentials

import (
	"errors"
	"sync"
)

// idLen — длина идентификатора секрета: hex sha256.
const idLen = 64

var (
	// ErrNotFound — секрета с указанным идентификатором нет.
	ErrNotFound = errors.New("credentials: секрет не найден")

	// ErrUnavailable — системное хранилище на этой платформе недоступно.
	ErrUnavailable = errors.New("credentials: системное хранилище недоступно")

	// ErrInvalidID — идентификатор не соответствует формату
	// (64 строчных шестнадцатеричных символа).
	ErrInvalidID = errors.New("credentials: недопустимый идентификатор секрета")
)

// CredentialStore — контракт хранилища секретов. Put перезаписывает
// существующий секрет, Get возвращает копию, Delete идемпотентен
// (отсутствие секрета ошибкой не считается). Реализации безопасны для
// конкурентного использования.
type CredentialStore interface {
	Put(id string, secret []byte) error
	Get(id string) ([]byte, error)
	Delete(id string) error
}

// validID проверяет, что id — 64 строчных шестнадцатеричных символа.
func validID(id string) bool {
	if len(id) != idLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		if c := id[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Memory — конкурентно-безопасное хранилище секретов в памяти процесса.
// Байты копируются при записи и чтении, при перезаписи, удалении и Clear —
// обнуляются. Удовлетворяет CredentialStore.
type Memory struct {
	mu sync.Mutex
	m  map[string][]byte
}

// NewMemory создаёт пустое хранилище в памяти.
func NewMemory() *Memory {
	return &Memory{m: make(map[string][]byte)}
}

// Put сохраняет копию секрета, обнуляя предыдущее значение.
func (m *Memory) Put(id string, secret []byte) error {
	if !validID(id) {
		return ErrInvalidID
	}
	buf := make([]byte, len(secret))
	copy(buf, secret)
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, ok := m.m[id]; ok {
		clear(old)
	}
	m.m[id] = buf
	return nil
}

// Get возвращает копию секрета или ErrNotFound.
func (m *Memory) Get(id string) ([]byte, error) {
	if !validID(id) {
		return nil, ErrInvalidID
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	secret, ok := m.m[id]
	if !ok {
		return nil, ErrNotFound
	}
	buf := make([]byte, len(secret))
	copy(buf, secret)
	return buf, nil
}

// Delete обнуляет и удаляет секрет; отсутствие секрета — не ошибка.
func (m *Memory) Delete(id string) error {
	if !validID(id) {
		return ErrInvalidID
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if secret, ok := m.m[id]; ok {
		clear(secret)
		delete(m.m, id)
	}
	return nil
}

// Clear обнуляет и удаляет все секреты (вызывается при закрытии приложения).
func (m *Memory) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, secret := range m.m {
		clear(secret)
	}
	clear(m.m)
}
