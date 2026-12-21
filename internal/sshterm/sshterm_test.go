package sshterm

import (
	"context"
	"strings"
	"testing"
)

// Проверка адресов: мусор и символы, опасные для known_hosts, отклоняются.
func TestConfigNormalize(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		host string
		port int
		cols int
		rows int
		err  string
	}{
		{"пустой адрес", Config{User: "u"}, "", 0, 0, 0, "пустой адрес"},
		{"адрес с пробелом", Config{Host: "a b", User: "u"}, "", 0, 0, 0, "недопустимый адрес"},
		{"адрес с запятой", Config{Host: "a,b", User: "u"}, "", 0, 0, 0, "недопустимый адрес"},
		{"адрес с переводом строки", Config{Host: "a\nb", User: "u"}, "", 0, 0, 0, "недопустимый адрес"},
		{"wildcard-адрес", Config{Host: "*", User: "u"}, "", 0, 0, 0, "недопустимый адрес"},
		{"хэшированный адрес", Config{Host: "|1|aaa", User: "u"}, "", 0, 0, 0, "недопустимый адрес"},
		{"порт 0 = 22", Config{Host: "srv", User: "u"}, "srv", 22, 80, 24, ""},
		{"порт вне диапазона", Config{Host: "srv", User: "u", Port: 70000}, "", 0, 0, 0, "недопустимый порт"},
		{"размер вне диапазона", Config{Host: "srv", User: "u", Cols: -1}, "", 0, 0, 0, "недопустимый размер"},
		{"IPv6", Config{Host: "::1", User: "u"}, "::1", 22, 80, 24, ""},
		{"IPv4", Config{Host: "192.168.1.10", User: "u"}, "192.168.1.10", 22, 80, 24, ""},
		{"имя в нижний регистр", Config{Host: "SRV.Example.COM", User: "u"}, "srv.example.com", 22, 80, 24, ""},
		{"пустой пользователь", Config{Host: "srv"}, "", 0, 0, 0, "пустое имя"},
		{"пользователь с пробелом", Config{Host: "srv", User: "a b"}, "", 0, 0, 0, "недопустимое имя"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host, port, cols, rows, err := tc.cfg.normalize()
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("ожидали ошибку с %q, получили %v", tc.err, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("неожидали ошибку: %v", err)
			}
			if host != tc.host || port != tc.port || cols != tc.cols || rows != tc.rows {
				t.Fatalf("получили %q %d %d %d, ожидали %q %d %d %d", host, port, cols, rows, tc.host, tc.port, tc.cols, tc.rows)
			}
		})
	}
}

// Без запроса пароля Open отказывает до какого-либо соединения.
func TestOpenRequiresPasswordPrompt(t *testing.T) {
	_, err := Open(context.Background(), Config{Host: "srv", User: "u"}, Prompts{})
	if err == nil || !strings.Contains(err.Error(), "парол") {
		t.Fatalf("ожидали отказ без запроса пароля, получили %v", err)
	}
}
