package sshterm

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func anyPrompt() Prompts {
	return Prompts{
		Password:   func() (string, error) { return "p", nil },
		Passphrase: func() (string, error) { return "s", nil },
		Challenge: func(name, instruction string, questions []string, echo []bool) ([]string, error) {
			return make([]string, len(questions)), nil
		},
	}
}

// writeKeyFile кладёт ключ во временный файл и возвращает его путь.
func writeKeyFile(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "id_test")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// ed25519Key — незашифрованный ключ в PEM PKCS#8.
func ed25519KeyPEM(t *testing.T) []byte {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

// Сборка методов: настройки и обязательные запросы проверяются до
// соединения; MFA не дублирует keyboard-interactive.
func TestBuildAuthMethods(t *testing.T) {
	keyPath := writeKeyFile(t, ed25519KeyPEM(t))
	cases := []struct {
		name    string
		cfg     Config
		prompts Prompts
		methods int
		err     string
	}{
		{"пустой метод = пароль", Config{}, anyPrompt(), 1, ""},
		{"пароль", Config{Auth: "password"}, anyPrompt(), 1, ""},
		{"пароль без запроса", Config{Auth: "password"}, Prompts{}, 0, "не задан запрос пароля"},
		{"неизвестный метод", Config{Auth: "publickey"}, anyPrompt(), 0, "неизвестный метод"},
		{"ключ без пути", Config{Auth: "key"}, anyPrompt(), 0, "не указан файл ключа"},
		{"ключ: файла нет", Config{Auth: "key", KeyPath: filepath.Join(t.TempDir(), "нет")}, anyPrompt(), 0, "не найден"},
		{"ключ: сетевой адрес", Config{Auth: "key", KeyPath: "https://srv/key"}, anyPrompt(), 0, "локальным файлом"},
		{"ключ", Config{Auth: "key", KeyPath: keyPath}, anyPrompt(), 1, ""},
		{"interactive без запроса", Config{Auth: "interactive"}, Prompts{}, 0, "не задан запрос"},
		{"interactive", Config{Auth: "interactive"}, anyPrompt(), 1, ""},
		{"MFA без запроса", Config{MFA: true}, Prompts{Password: anyPrompt().Password}, 0, "не задан запрос подтверждения MFA"},
		{"пароль + MFA", Config{MFA: true}, anyPrompt(), 2, ""},
		{"interactive + MFA без дубля", Config{Auth: "interactive", MFA: true}, anyPrompt(), 1, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			methods, conn, err := buildAuthMethods(context.Background(), tc.cfg, tc.prompts, nil)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("ожидали ошибку с %q, получили %v", tc.err, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("неожидали ошибку: %v", err)
			}
			if conn != nil {
				t.Fatal("соединение агента не ожидалось")
			}
			if len(methods) != tc.methods {
				t.Fatalf("методов: %d, ожидали %d", len(methods), tc.methods)
			}
		})
	}
}

// Агент: соединение возвращается Open (он закрывает его после
// рукопожатия), отказ и отмена дозвона не молчат.
func TestBuildAgentAuth(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	methods, conn, err := buildAuthMethods(context.Background(), Config{Auth: "agent"}, anyPrompt(), func(context.Context) (net.Conn, error) {
		return client, nil
	})
	if err != nil {
		t.Fatalf("неожидали ошибку: %v", err)
	}
	if len(methods) != 1 {
		t.Fatalf("методов: %d, ожидали 1", len(methods))
	}
	if conn != client {
		t.Fatal("ожидали соединение агента из dialAgent")
	}
	if err := conn.Close(); err != nil {
		t.Logf("закрытие фейка: %v", err)
	}

	_, _, err = buildAuthMethods(context.Background(), Config{Auth: "agent"}, anyPrompt(), func(context.Context) (net.Conn, error) {
		return nil, errors.New("агент молчит")
	})
	if err == nil || !strings.Contains(err.Error(), "агент молчит") {
		t.Fatalf("ожидали ошибку дозвона, получили %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = buildAuthMethods(ctx, Config{Auth: "agent"}, anyPrompt(), func(ctx context.Context) (net.Conn, error) {
		return nil, ctx.Err() // как реальный дозвон: отмену видно сразу
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидали context.Canceled, получили %v", err)
	}
}

// Полный круг с фейковым агентом: ключница x/crypto обслуживает наш
// клиент агента по каналу — ключи реально проходят по протоколу.
func TestAgentSignersOverFake(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyring := agent.NewKeyring()
	if err := keyring.Add(agent.AddedKey{PrivateKey: priv, Comment: "тест"}); err != nil {
		t.Fatal(err)
	}
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	go agent.ServeAgent(keyring, server)

	signers, err := agentSigners(client)()
	if err != nil {
		t.Fatalf("неожидали ошибку: %v", err)
	}
	if len(signers) != 1 || signers[0].PublicKey().Type() != ssh.KeyAlgoED25519 {
		t.Fatalf("ожидали один ed25519-ключ, получили %d", len(signers))
	}
	// После закрытия соединения (Open закрывает агент после рукопожатия)
	// список ключей больше не получить.
	if err := client.Close(); err != nil {
		t.Logf("закрытие фейка: %v", err)
	}
	if _, err := agentSigners(client)(); err == nil {
		t.Fatal("ожидали ошибку после закрытия соединения агента")
	}
}

// Препятствия keyboard-interactive: лимит раундов и вопросов,
// контроль числа ответов, пустой запрос не тревожит пользователя.
func TestKeyboardChallenge(t *testing.T) {
	called := false
	ask := func(name, instruction string, questions []string, echo []bool) ([]string, error) {
		called = true
		if name != "srv" || instruction != "введите код" || len(questions) != 1 || len(echo) != 1 {
			t.Fatalf("получили %q %q %v %v", name, instruction, questions, echo)
		}
		return []string{"123456"}, nil
	}
	cb := keyboardChallenge(ask)
	answers, err := cb("srv", "введите код", []string{"Код:"}, []bool{false})
	if err != nil || len(answers) != 1 || answers[0] != "123456" {
		t.Fatalf("получили %v, %v", answers, err)
	}
	if !called {
		t.Fatal("запрос не дошёл до UI")
	}

	// Информационное сообщение без вопросов — без обращения к UI.
	called = false
	if answers, err = cb("srv", "баннер", nil, nil); err != nil || answers != nil || called {
		t.Fatalf("пустой запрос: %v, %v, вызов UI=%v", answers, err, called)
	}

	// Слишком много вопросов в раунде.
	if _, err := cb("srv", "", make([]string, maxChallengeQuestions+1), nil); err == nil || !strings.Contains(err.Error(), "много вопросов") {
		t.Fatalf("ожидали отказ по числу вопросов, получили %v", err)
	}

	// Число ответов должно совпадать с числом вопросов.
	bad := keyboardChallenge(func(name, instruction string, questions []string, echo []bool) ([]string, error) {
		return nil, nil
	})
	if _, err := bad("srv", "", []string{"Код:"}, []bool{false}); err == nil || !strings.Contains(err.Error(), "ответов") {
		t.Fatalf("ожидали отказ по числу ответов, получили %v", err)
	}

	// Лимит раундов на подключение.
	one := keyboardChallenge(func(name, instruction string, questions []string, echo []bool) ([]string, error) {
		return []string{"a"}, nil
	})
	for i := 0; i < maxKeyboardRounds; i++ {
		if _, err := one("srv", "", []string{"Код:"}, []bool{false}); err != nil {
			t.Fatalf("раунд %d неожидали ошибку: %v", i+1, err)
		}
	}
	if _, err := one("srv", "", []string{"Код:"}, []bool{false}); err == nil || !strings.Contains(err.Error(), "раундов") {
		t.Fatalf("ожидали отказ по числу раундов, получили %v", err)
	}
}

// Незашифрованный ключ читается без запроса фразы.
func TestLoadKeySignerPlain(t *testing.T) {
	path := writeKeyFile(t, ed25519KeyPEM(t))
	signers, err := loadKeySigner(path, Prompts{})
	if err != nil {
		t.Fatalf("неожидали ошибку: %v", err)
	}
	if len(signers) != 1 || signers[0].PublicKey().Type() != ssh.KeyAlgoED25519 {
		t.Fatalf("ожидали один ed25519-подписант, получили %d", len(signers))
	}
}

// Зашифрованный ключ: без запроса фразы и с неверной фразой отказ,
// с верной — подписант; лимит размера файла соблюдается.
func TestLoadKeySignerEncryptedAndLimit(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const phrase = "секретная фраза"
	block, err := x509.EncryptPEMBlock(rand.Reader, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(priv), []byte(phrase), x509.PEMCipherAES256)
	if err != nil {
		t.Fatal(err)
	}
	path := writeKeyFile(t, pem.EncodeToMemory(block))

	if _, err := loadKeySigner(path, Prompts{}); err == nil || !strings.Contains(err.Error(), "фразой") {
		t.Fatalf("ожидали отказ без запроса фразы, получили %v", err)
	}
	wrong := Prompts{Passphrase: func() (string, error) { return "неверная", nil }}
	if _, err := loadKeySigner(path, wrong); err == nil || !strings.Contains(err.Error(), "расшифровать") {
		t.Fatalf("ожидали отказ с неверной фразой, получили %v", err)
	}
	right := Prompts{Passphrase: func() (string, error) { return phrase, nil }}
	signers, err := loadKeySigner(path, right)
	if err != nil {
		t.Fatalf("неожидали ошибку: %v", err)
	}
	if len(signers) != 1 || signers[0].PublicKey().Type() != ssh.KeyAlgoRSA {
		t.Fatalf("ожидали один rsa-подписант, получили %d", len(signers))
	}

	// Превышение размера файла отклоняется ещё при чтении.
	big := writeKeyFile(t, make([]byte, maxKeySize+1))
	if _, err := loadKeySigner(big, Prompts{}); err == nil || !strings.Contains(err.Error(), "больше") {
		t.Fatalf("ожидали отказ по размеру, получили %v", err)
	}
}

// Каталог вместо файла ключа отклоняется проверкой пути.
func TestCheckKeyFileDirectory(t *testing.T) {
	if err := checkKeyFile(t.TempDir()); err == nil || !strings.Contains(err.Error(), "обычным файлом") {
		t.Fatalf("ожидали отказ для каталога, получили %v", err)
	}
}
