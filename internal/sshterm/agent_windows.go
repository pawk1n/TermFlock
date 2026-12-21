//go:build windows

package sshterm

import (
	"context"
	"fmt"
	"net"

	"github.com/Microsoft/go-winio"
)

// windowsAgentPipe — именованный канал системного агента OpenSSH
// (служба OpenSSH Authentication Agent).
const windowsAgentPipe = `\\.\pipe\openssh-ssh-agent`

// dialAgent подключается к системному SSH-агенту Windows по его
// именованному каналу; контекст прерывает ожидание занятого канала.
// Агент используется только для подписи в рукопожатии, пересылка
// ключей на сервер (agent forwarding) не выполняется.
func dialAgent(ctx context.Context) (net.Conn, error) {
	conn, err := winio.DialPipeContext(ctx, windowsAgentPipe)
	if err != nil {
		return nil, fmt.Errorf("подключение к SSH-агенту (канал %s): %w", windowsAgentPipe, err)
	}
	return conn, nil
}
