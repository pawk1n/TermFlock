//go:build windows && !portable

package credentials

import (
	"errors"
	"fmt"

	"github.com/danieljoos/wincred"
)

// namespace — префикс целевых имён generic-credentials приложения.
const namespace = "TermFlock/SSH/"

// maxBlobSize — предел Windows Credential Manager на размер секрета.
const maxBlobSize = 2560

// systemStore хранит секреты в Windows Credential Manager текущего
// пользователя: generic-credentials с целевым именем TermFlock/SSH/<id> и
// PersistLocalMachine (сохраняются между сеансами на этой машине).
// Перечисление и чтение чужих целевых имён не используется.
type systemStore struct{}

// NewSystem возвращает системное хранилище секретов.
func NewSystem() CredentialStore { return systemStore{} }

// Put сохраняет секрет под целевым именем TermFlock/SSH/<id>.
func (systemStore) Put(id string, secret []byte) error {
	if !validID(id) {
		return ErrInvalidID
	}
	if len(secret) > maxBlobSize {
		return errors.New("credentials: секрет слишком велик для системного хранилища")
	}
	cred := wincred.NewGenericCredential(namespace + id)
	cred.Persist = wincred.PersistLocalMachine
	cred.CredentialBlob = secret
	if err := cred.Write(); err != nil {
		return fmt.Errorf("credentials: не удалось записать секрет: %w", err)
	}
	return nil
}

// Get возвращает секрет или ErrNotFound.
func (systemStore) Get(id string) ([]byte, error) {
	if !validID(id) {
		return nil, ErrInvalidID
	}
	cred, err := wincred.GetGenericCredential(namespace + id)
	if err != nil {
		if errors.Is(err, wincred.ErrElementNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("credentials: не удалось прочитать секрет: %w", err)
	}
	if cred == nil {
		return nil, ErrNotFound
	}
	return cred.CredentialBlob, nil
}

// Delete удаляет секрет; отсутствие секрета — не ошибка (идемпотентно).
func (systemStore) Delete(id string) error {
	if !validID(id) {
		return ErrInvalidID
	}
	cred := wincred.NewGenericCredential(namespace + id)
	if err := cred.Delete(); err != nil {
		if errors.Is(err, wincred.ErrElementNotFound) {
			return nil
		}
		return fmt.Errorf("credentials: не удалось удалить секрет: %w", err)
	}
	return nil
}
