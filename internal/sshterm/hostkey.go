package sshterm

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Ключи сервера проверяются строго, без обхода:
//   - ~/.ssh/known_hosts пользователя — только чтение;
//   - os.UserConfigDir()/TermFlock/known_hosts — сюда попадают ключи,
//     подтверждённые пользователем через Prompts.Trust;
//   - изменение или отзыв ключа = отказ, подтверждение не предлагается;
//     ошибка чтения или записи = отказ, файл не портится.

var (
	knownHostsMu sync.Mutex
	// ErrHostKeyChanged — сервер предъявил ключ, отличный от известного.
	ErrHostKeyChanged = errors.New("ключ сервера изменился")
	// ErrHostKeyRevoked — ключ сервера помечен @revoked в known_hosts.
	ErrHostKeyRevoked = errors.New("ключ сервера отозван")
	// ErrUntrusted — пользователь не подтвердил новый ключ сервера.
	ErrUntrusted = errors.New("ключ сервера не подтверждён")
)

// hostKeyChecker проверяет ключ сервера по обоим known_hosts и для
// неизвестных ключей спрашивает подтверждение, сохраняя результат в
// файл TermFlock.
type hostKeyChecker struct {
	known    ssh.HostKeyCallback // nil — файлов known_hosts нет
	userFile string
	appFile  string // файл TermFlock; "" — каталог недоступен
	trust    func(algorithm, fingerprint string) (bool, error)
}

// newHostKeyChecker строит проверку из существующих known_hosts.
// Отсутствующие файлы допускаются; прочие ошибки — отказ.
func newHostKeyChecker(userFile, appFile string, trust func(algorithm, fingerprint string) (bool, error)) (*hostKeyChecker, error) {
	var files []string
	for _, path := range []string{userFile, appFile} {
		if path == "" {
			continue
		}
		ok, err := fileExists(path)
		if err != nil {
			return nil, fmt.Errorf("known_hosts %s: %w", path, err)
		}
		if ok {
			files = append(files, path)
		}
	}
	c := &hostKeyChecker{userFile: userFile, appFile: appFile, trust: trust}
	if len(files) > 0 {
		cb, err := knownhosts.New(files...)
		if err != nil {
			return nil, fmt.Errorf("known_hosts: %w", err)
		}
		c.known = cb
	}
	return c, nil
}

// check — HostKeyCallback: nil только для известного или подтверждённого
// ключа. Изменение и отзыв не обходятся подтверждением.
func (c *hostKeyChecker) verify(hostname string, remote net.Addr, key ssh.PublicKey) error {
	alg, fp := key.Type(), ssh.FingerprintSHA256(key)
	if c.known != nil {
		err := c.known(hostname, remote, key)
		if err == nil {
			return nil
		}
		var revoked *knownhosts.RevokedError
		if errors.As(err, &revoked) {
			return fmt.Errorf("%w: %s %s", ErrHostKeyRevoked, alg, fp)
		}
		var keyErr *knownhosts.KeyError
		if !errors.As(err, &keyErr) {
			return fmt.Errorf("проверка known_hosts: %w", err)
		}
		if len(keyErr.Want) > 0 {
			// Хост известен с другим ключом: возможна подмена.
			return fmt.Errorf("%w: %s %s", ErrHostKeyChanged, alg, fp)
		}
		// Пустой Want — ключ неизвестен, спрашиваем подтверждение.
	}
	return ErrUntrusted
}

func (c *hostKeyChecker) check(hostname string, remote net.Addr, key ssh.PublicKey) error {
	if err := c.verify(hostname, remote, key); err != ErrUntrusted {
		return err
	}
	if c.trust == nil {
		return errors.New("не задан запрос подтверждения ключа")
	}
	alg, fp := key.Type(), ssh.FingerprintSHA256(key)
	ok, err := c.trust(alg, fp)
	if err != nil {
		return fmt.Errorf("подтверждение ключа: %w", err)
	}
	if !ok {
		return fmt.Errorf("%w: %s %s", ErrUntrusted, alg, fp)
	}
	// Другая вкладка могла подтвердить ключ, пока пользователь отвечал.
	// Перепроверяем и записываем под одной блокировкой, без ожидания UI.
	knownHostsMu.Lock()
	defer knownHostsMu.Unlock()
	fresh, err := newHostKeyChecker(c.userFile, c.appFile, nil)
	if err != nil {
		return err
	}
	if err := fresh.verify(hostname, remote, key); err != ErrUntrusted {
		return err
	}
	return appendKnownKey(c.appFile, hostname, key)
}

// appendKnownKey добавляет запись в known_hosts TermFlock. Запись
// атомарна (временный файл + переименование): при сбое исходный файл
// остаётся нетронутым, а ошибка означает отказ в подключении.
func appendKnownKey(path, addr string, key ssh.PublicKey) error {
	if path == "" {
		return errors.New("не определён каталог конфигурации TermFlock")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("каталог known_hosts: %w", err)
	}

	// Адрес уже проверён Open, алгоритм и base64-блоб ключа не содержат
	// пробелов и переводов строки; проверка перевода — страховка от
	// порчи файла.
	line := knownhosts.Line([]string{addr}, key)
	if strings.ContainsAny(line, "\r\n") {
		return errors.New("недопустимая запись known_hosts")
	}

	content, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("чтение known_hosts: %w", err)
	}
	buf := make([]byte, 0, len(content)+len(line)+2)
	buf = append(buf, content...)
	if len(buf) > 0 && buf[len(buf)-1] != '\n' {
		buf = append(buf, '\n')
	}
	buf = append(buf, line...)
	buf = append(buf, '\n')

	tmp, err := os.CreateTemp(dir, "known_hosts-")
	if err != nil {
		return fmt.Errorf("known_hosts: %w", err)
	}
	tmpName := tmp.Name()
	if _, err = tmp.Write(buf); err == nil {
		err = tmp.Close()
	}
	if err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("запись known_hosts: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("обновление known_hosts: %w", err)
	}
	return nil
}

// defaultKnownHostsFiles возвращает пути known_hosts: пользовательский
// (только чтение) и собственный TermFlock. Пустая строка — путь не
// определён в этом окружении.
func defaultKnownHostsFiles() (user, app string) {
	if home, err := os.UserHomeDir(); err == nil {
		user = filepath.Join(home, ".ssh", "known_hosts")
	}
	if dir, err := os.UserConfigDir(); err == nil {
		app = filepath.Join(dir, "TermFlock", "known_hosts")
	}
	return user, app
}

// fileExists различает отсутствие файла (допустимо) и ошибки доступа.
func fileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}
