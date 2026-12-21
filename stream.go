package main

import (
	"bytes"
	"errors"
	"io"
	"net"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/crypto/ssh"
	"termflock/internal/library"
	"termflock/internal/sshterm"
)

// One stream per connection. Control frames are JSON objects; terminal bytes
// have a single zero prefix, so remote output can never become a UI prompt.
func (l *Library) handleTerminal(c *application.StreamConn) {
	defer c.Close()
	var start struct {
		Mode      string
		ProfileID int64
		Override  bool
		sshterm.Config
	}
	if err := c.ReceiveJSON(&start); err != nil {
		return
	}
	if start.Mode == "echo" {
		echo(c)
		return
	}
	if start.Mode != "ssh" {
		return
	}

	// Resolve stored secrets only when the SSH client requests this particular
	// method, after host verification. Never reuse a password for a challenge.
	var remember library.SecretChange
	secret := func(kind string) (string, error) {
		if !start.Override && start.ProfileID != 0 {
			if store, err := l.open(); err == nil {
				if value, err := store.Lookup(start.ProfileID, start.Config); err == nil {
					return value, nil
				}
			}
		}
		var reply struct{ Password, Passphrase, Scope string }
		if err := prompt(c, map[string]string{"type": kind}, &reply); err != nil {
			return "", err
		}
		value := reply.Password
		if kind == "passphrase" {
			value = reply.Passphrase
		}
		if reply.Scope == "device" || reply.Scope == "session" {
			remember = library.SecretChange{Scope: reply.Scope, Value: value}
		}
		return value, nil
	}
	session, err := sshterm.Open(c.Context(), start.Config, sshterm.Prompts{
		Trust: func(algorithm, fingerprint string) (bool, error) {
			var reply struct{ Trust bool }
			err := prompt(c, map[string]string{
				"type": "trust", "algorithm": algorithm, "fingerprint": fingerprint,
			}, &reply)
			return reply.Trust, err
		},
		Password:   func() (string, error) { return secret("password") },
		Passphrase: func() (string, error) { return secret("passphrase") },
		Challenge: func(name, instruction string, questions []string, echo []bool) ([]string, error) {
			var reply struct{ Answers []string }
			err := prompt(c, map[string]any{
				"type": "challenge", "name": name, "instruction": instruction,
				"questions": questions, "echo": echo,
			}, &reply)
			return reply.Answers, err
		},
	})
	if err != nil {
		_ = c.SendJSON(map[string]string{"type": "error", "message": err.Error()})
		return
	}
	defer session.Close()
	profileID, warning := start.ProfileID, ""
	if remember.Scope != "" {
		store, saveErr := l.open()
		if saveErr == nil {
			profileID, warning, saveErr = store.Remember(start.ProfileID, start.Config, remember)
		}
		remember = library.SecretChange{}
		if saveErr != nil {
			profileID = start.ProfileID
			warning = "Сеанс открыт, но пароль не сохранён: " + saveErr.Error()
		}
	}
	if c.SendJSON(map[string]any{"type": "ready", "profileId": profileID, "warning": warning}) != nil {
		return
	}

	// Keep at most 512 KiB in flight, including xterm's asynchronous write queue.
	pending := make(chan struct{}, 16)
	// Terminal input and resize are written by one background writer with a
	// bounded queue (input.go), so a stalled SSH stdin can never block ACK,
	// SFTP or resize handling; overflow is reported instead of lost.
	// finish is the single completion path from here on: it arbitrates the
	// one final frame between this goroutine, receiveInput and the writer,
	// then closes the stream (context cancel breaks TCP) before the session.
	input := newInputWriter(session, c)
	go input.run()
	go receiveInput(c, session, pending, input)
	err = sendOutput(c, session, pending)
	if err == nil {
		err = session.Wait()
	}
	input.finish(finalEvent(err))
}

// finalEvent maps the session outcome to the one final frame: ended, exit
// code or error. A closed stream needs no frame: the transport drops data
// frames of a cancelled connection, so TrySend in finish is best effort.
func finalEvent(err error) any {
	var exit *ssh.ExitError
	var missing *ssh.ExitMissingError
	var network net.Error
	switch {
	case err == nil:
		return map[string]string{"type": "ended"}
	case errors.As(err, &exit) && exit.Signal() == "":
		return map[string]any{"type": "ended", "code": exit.ExitStatus()}
	case errors.As(err, &missing), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return map[string]string{"type": "error", "message": "Сервер закрыл канал без статуса завершения."}
	case errors.As(err, &network) && network.Timeout():
		return map[string]string{"type": "error", "message": "Сервер не ответил вовремя."}
	default:
		return map[string]string{"type": "error", "message": "SSH-соединение прервано: " + err.Error()}
	}
}

func prompt(c *application.StreamConn, question, reply any) error {
	if err := c.SendJSON(question); err != nil {
		return err
	}
	// A handshake deadline on the SSH socket alone cannot unblock a UI callback.
	timer := time.AfterFunc(2*time.Minute, func() { _ = c.Close() })
	defer timer.Stop()
	return c.ReceiveJSON(reply)
}

func sendOutput(c *application.StreamConn, src io.Reader, pending chan<- struct{}) error {
	buf := make([]byte, 32*1024+1)
	for {
		n, err := src.Read(buf[1:])
		if n > 0 {
			select {
			case pending <- struct{}{}:
			case <-c.Context().Done():
				return c.Context().Err()
			}
			// Wails retains the slice until the WebView receives the frame.
			if sendErr := c.Send(bytes.Clone(buf[:n+1])); sendErr != nil {
				return sendErr
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// receiveInput reads frames until the stream closes. Input bytes and resizes
// are handed to the background writer; ACK and SFTP are handled here, never
// waiting for a blocked SSH stdin write. On exit it finishes the connection
// (no final frame) unless another goroutine already did.
func receiveInput(c *application.StreamConn, session *sshterm.Session, pending <-chan struct{}, input *inputWriter) {
	defer input.finish(nil)
	var files fileQueue
	loop := &inputLoop{
		pending: pending,
		input:   input,
		submit:  func(r fileRequest) { files.submit(c, session, r) },
	}
	for {
		frame, err := c.Receive()
		if err != nil || len(frame) == 0 || !loop.frame(frame) {
			return
		}
	}
}

// Local loopback exercises the same byte transport without a shell or network.
func echo(c *application.StreamConn) {
	if c.SendJSON(map[string]string{"type": "ready"}) != nil {
		return
	}
	for {
		frame, err := c.Receive()
		if err != nil || len(frame) == 0 {
			return
		}
		if frame[0] == 0 && c.Send(frame) != nil {
			return
		}
	}
}
