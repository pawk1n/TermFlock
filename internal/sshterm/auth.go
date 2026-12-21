// Аутентификация (этап 0.2.4): пароль, приватный ключ из локального
// файла, системный SSH-агент, keyboard-interactive; MFA добавляет
// keyboard-interactive вторым методом. Запросы секретов выполняются
// библиотекой в рукопожатии — уже после проверки ключа сервера; сами
// значения нигде не логируются и не сохраняются.
package sshterm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Методы аутентификации Config.Auth; пустое значение — пароль, как в
// предыдущих этапах.
const (
	authPassword    = "password"
	authKey         = "key"
	authAgent       = "agent"
	authInteractive = "interactive"
)

// Пределы: реальный приватный ключ заведомо меньше 1 МиБ, серверу не
// нужно много раундов MFA и вопросов в раунде — всё сверх этого
// выглядит как злонамеренный или сломанный сервер.
const (
	maxKeySize            = 1 << 20
	maxKeyboardRounds     = 4
	maxChallengeQuestions = 4
)

// buildAuthMethods собирает методы аутентификации по Config. dialAgent
// открывает соединение с SSH-агентом (подменяется в тестах) и должен
// поддерживать контекст. Возвращает соединение агента — nil, если агент
// не используется: оно нужно только в рукопожатии, его закрытием
// владеет Open.
func buildAuthMethods(ctx context.Context, cfg Config, prompts Prompts, dialAgent func(context.Context) (net.Conn, error)) (methods []ssh.AuthMethod, agentConn net.Conn, err error) {
	kind := cfg.Auth
	switch kind {
	case "":
		kind = authPassword
	case authPassword, authKey, authAgent, authInteractive:
	default:
		return nil, nil, fmt.Errorf("неизвестный метод аутентификации: %q", cfg.Auth)
	}

	switch kind {
	case authPassword:
		if prompts.Password == nil {
			return nil, nil, errors.New("не задан запрос пароля")
		}
		methods = append(methods, ssh.PasswordCallback(prompts.Password))
	case authKey:
		if cfg.KeyPath == "" {
			return nil, nil, errors.New("не указан файл ключа (Config.KeyPath)")
		}
		// Путь проверяем заранее, чтобы ошибки файла не всплывали
		// посреди рукопожатия; сама фраза запрашивается позже.
		if err := checkKeyFile(cfg.KeyPath); err != nil {
			return nil, nil, err
		}
		methods = append(methods, ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			return loadKeySigner(cfg.KeyPath, prompts)
		}))
	case authAgent:
		if cfg.MFA && prompts.Challenge == nil {
			return nil, nil, errors.New("не задан запрос подтверждения MFA")
		}
		dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
		defer cancel()
		conn, err := dialAgent(dialCtx)
		if err != nil {
			return nil, nil, err
		}
		agentConn = conn
		// Список ключей агент отдаёт лениво — тоже в рукопожатии.
		methods = append(methods, ssh.PublicKeysCallback(agentSigners(conn)))
	case authInteractive:
		if prompts.Challenge == nil {
			return nil, nil, errors.New("не задан запрос для keyboard-interactive")
		}
		methods = append(methods, ssh.KeyboardInteractive(keyboardChallenge(prompts.Challenge)))
	}

	// MFA: keyboard-interactive вторым методом к выбранному; для
	// interactive он уже есть — не дублируем.
	if cfg.MFA && kind != authInteractive {
		if prompts.Challenge == nil {
			return nil, nil, errors.New("не задан запрос подтверждения MFA")
		}
		methods = append(methods, ssh.KeyboardInteractive(keyboardChallenge(prompts.Challenge)))
	}
	return methods, agentConn, nil
}

// keyboardChallenge оборачивает Prompts.Challenge для ssh: считает
// раунды (счётчик на одно подключение), ограничивает вопросы в раунде
// и проверяет число ответов. Информационное сообщение без вопросов
// не показывается пользователю — серверу просто отправляется пустой
// ответ.
func keyboardChallenge(ask func(name, instruction string, questions []string, echo []bool) ([]string, error)) ssh.KeyboardInteractiveChallenge {
	rounds := 0
	return func(name, instruction string, questions []string, echos []bool) ([]string, error) {
		rounds++
		if rounds > maxKeyboardRounds {
			return nil, fmt.Errorf("превышено число раундов keyboard-interactive (%d)", maxKeyboardRounds)
		}
		if len(questions) == 0 {
			return nil, nil
		}
		if len(questions) > maxChallengeQuestions {
			return nil, fmt.Errorf("сервер прислал слишком много вопросов: %d", len(questions))
		}
		answers, err := ask(name, instruction, questions, echos)
		if err != nil {
			return nil, fmt.Errorf("ответ на запрос сервера: %w", err)
		}
		if len(answers) != len(questions) {
			return nil, fmt.Errorf("получено %d ответов на %d вопросов", len(answers), len(questions))
		}
		return answers, nil
	}
}

// checkKeyFile проверяет путь ключа до соединения: файл локальный
// (никаких адресов и нестандартных файлов), обычный и не слишком
// большой.
func checkKeyFile(path string) error {
	if strings.Contains(path, "://") || strings.HasPrefix(filepath.ToSlash(path), "//") {
		return errors.New("ключ должен быть локальным файлом, а не сетевым адресом")
	}
	fi, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("файл ключа не найден: %s", path)
		}
		return fmt.Errorf("файл ключа: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("файл ключа не является обычным файлом: %s", path)
	}
	if fi.Size() > maxKeySize {
		return fmt.Errorf("файл ключа больше %d МиБ", maxKeySize>>20)
	}
	return nil
}

// loadKeySigner читает и разбирает приватный ключ. Вызывается
// библиотекой в рукопожатии, поэтому парольная фраза запрашивается
// уже после проверки ключа сервера; копия фразы затирается сразу
// после расшифровки.
func loadKeySigner(path string, prompts Prompts) ([]ssh.Signer, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("чтение файла ключа: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxKeySize+1))
	defer clear(data)
	if err != nil {
		return nil, fmt.Errorf("чтение файла ключа: %w", err)
	}
	if len(data) > maxKeySize {
		return nil, fmt.Errorf("файл ключа больше %d МиБ", maxKeySize>>20)
	}

	signer, err := ssh.ParsePrivateKey(data)
	if err == nil {
		return []ssh.Signer{signer}, nil
	}
	var missing *ssh.PassphraseMissingError
	if !errors.As(err, &missing) {
		return nil, fmt.Errorf("разбор ключа %s: %w", path, err)
	}
	if prompts.Passphrase == nil {
		return nil, errors.New("ключ защищён парольной фразой, но запрос фразы не задан")
	}
	pass, err := prompts.Passphrase()
	if err != nil {
		return nil, fmt.Errorf("запрос парольной фразы: %w", err)
	}
	phrase := []byte(pass)
	signer, err = ssh.ParsePrivateKeyWithPassphrase(data, phrase)
	for i := range phrase {
		phrase[i] = 0
	}
	if err != nil {
		return nil, errors.New("не удалось расшифровать ключ: неверная парольная фраза")
	}
	return []ssh.Signer{signer}, nil
}

// agentSigners возвращает ленивый список подписантов агента: ключи и
// подписи запрашиваются по мере надобности в рукопожатии.
func agentSigners(conn net.Conn) func() ([]ssh.Signer, error) {
	ag := agent.NewClient(conn)
	return func() ([]ssh.Signer, error) {
		signers, err := ag.Signers()
		if err != nil {
			return nil, fmt.Errorf("список ключей SSH-агента: %w", err)
		}
		return signers, nil
	}
}

// authFailHint подбирает пояснение к ErrAuthFailed по методу
// аутентификации.
func authFailHint(cfg Config) string {
	hint := "неверный пароль или сервер не принимает пароль"
	switch cfg.Auth {
	case authKey:
		hint = "сервер не принял ключ"
	case authAgent:
		hint = "агент не дал подходящего ключа или сервер его не принял"
	case authInteractive:
		hint = "сервер не принял ответы или не поддерживает keyboard-interactive"
	}
	if cfg.MFA && cfg.Auth != authInteractive {
		hint += "; проверьте также код подтверждения (MFA)"
	}
	return hint
}
