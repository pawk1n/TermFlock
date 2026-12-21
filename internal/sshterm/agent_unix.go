//go:build !windows

package sshterm

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
)

// dialAgent подключается к системному SSH-агенту через сокет из
// SSH_AUTH_SOCK. Агент используется только для подписи в рукопожатии,
// пересылка ключей на сервер (agent forwarding) не выполняется.
func dialAgent(ctx context.Context) (net.Conn, error) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return nil, errors.New("SSH-агент недоступен: не задана переменная SSH_AUTH_SOCK")
	}
	conn, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, "unix", sock)
	if err != nil {
		return nil, fmt.Errorf("подключение к SSH-агенту (%s): %w", sock, err)
	}
	return conn, nil
}
