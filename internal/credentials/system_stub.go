//go:build !windows || portable

package credentials

// systemStore — заглушка для Portable и платформ без Windows Credential Manager.
// Все операции возвращают ErrUnavailable: небезопасных замен (файл, реестр,
// открытый текст) пакет не предоставляет.
type systemStore struct{}

// NewSystem возвращает системное хранилище секретов; вне Windows оно
// недоступно.
func NewSystem() CredentialStore { return systemStore{} }

func (systemStore) Put(id string, secret []byte) error { return ErrUnavailable }

func (systemStore) Get(id string) ([]byte, error) { return nil, ErrUnavailable }

func (systemStore) Delete(id string) error { return ErrUnavailable }
