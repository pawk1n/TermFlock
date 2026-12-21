//go:build integration

// Стенд «SFTP завис, PTY жив»: встроенный SSH-сервер на 127.0.0.1:0 с
// одноразовым ключом, без оболочки и файловой системы. PTY-канал эхоит
// ввод, подсистема sftp отвечает на запросы, а один запрос по команде
// теста сервер принимает и не отвечает. Проверяется граница SFTPClient и
// Session: Kill не ждёт ответа сервера и не трогает PTY, после Kill тот же
// SSH принимает новый SFTP-канал, поздний ответ ничего не меняет, Close
// освобождает всё.

package sshterm

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// standTimeout — предел ожидания шага стенда: стенд локальный, шаги
// занимают миллисекунды, дольше ждём только при сбое.
const standTimeout = 3 * time.Second

// Пакеты SFTP v3 (draft-ietf-secsh-filexfer-02, раздел 3); в pkg/sftp
// константы не экспортированы.
const (
	sftpInit     = 1
	sftpVersion  = 2
	sftpRealpath = 16
	sftpStatus   = 101
	sftpName     = 104
	sftpOK       = 0 // SSH_FX_OK
)

// sftpStall — управляемое зависание подсистемы sftp. После arm() сервер
// принимает следующий запрос, закрывает held и не отвечает до release().
type sftpStall struct {
	armed       atomic.Bool
	held        chan struct{} // закрыт, когда запрос принят и держится
	resume      chan struct{} // закрывается в release(): сервер отвечает
	served      chan struct{} // закрыт, когда поздний ответ отправлен или канал уже закрыт
	releaseOnce sync.Once
}

func (s *sftpStall) arm() { s.armed.Store(true) }

// hold задерживает ровно один запрос после arm() до release(); true —
// запрос задержан. Вызывается сервером, когда запрос уже принят.
func (s *sftpStall) hold() bool {
	if !s.armed.Swap(false) {
		return false
	}
	close(s.held)
	<-s.resume
	return true
}

func (s *sftpStall) release() {
	s.releaseOnce.Do(func() { close(s.resume) })
}

// standServer — SSH-сервер стенда. Сессионный канал без оболочки: запросы
// pty-req и shell превращают его в эхо, запрос подсистемы sftp — в
// ответчик пакетов. wg учитывает все горутины стенда, серверные и
// клиентские: stop ждёт их завершения.
type standServer struct {
	listener net.Listener
	hostKey  ssh.PublicKey
	config   *ssh.ServerConfig
	stall    *sftpStall
	wg       sync.WaitGroup
}

// startStand поднимает сервер на 127.0.0.1:0 с одноразовым ключом хоста.
func startStand(t *testing.T) *standServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &standServer{
		listener: l,
		hostKey:  signer.PublicKey(),
		config: &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
			return nil, nil // пароль стенда фиктивный, проходит любой
		}},
		stall: &sftpStall{
			held:   make(chan struct{}),
			resume: make(chan struct{}),
			served: make(chan struct{}),
		},
	}
	s.config.AddHostKey(signer)
	s.spawn(func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			s.spawn(func() { s.serveConn(conn) })
		}
	})
	return s
}

// spawn запускает горутину стенда с учётом в wg.
func (s *standServer) spawn(fn func()) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		fn()
	}()
}

// stop закрывает слушатель и ждёт горутины стенда.
func (s *standServer) stop(t *testing.T) {
	t.Helper()
	_ = s.listener.Close()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(standTimeout):
		t.Error("горутины стенда не завершились")
	}
}

func (s *standServer) serveConn(conn net.Conn) {
	defer conn.Close()
	sconn, chans, reqs, err := ssh.NewServerConn(conn, s.config)
	if err != nil {
		return
	}
	defer sconn.Close()
	s.spawn(func() { ssh.DiscardRequests(reqs) })
	for nc := range chans {
		s.spawn(func() { s.serveSession(nc) })
	}
}

// serveSession обслуживает сессионный канал до его закрытия клиентом.
func (s *standServer) serveSession(nc ssh.NewChannel) {
	if nc.ChannelType() != "session" {
		_ = nc.Reject(ssh.Prohibited, "stand: session only")
		return
	}
	ch, reqs, err := nc.Accept()
	if err != nil {
		return
	}
	defer ch.Close()
	for req := range reqs {
		switch req.Type {
		case "pty-req":
			_ = req.Reply(true, nil)
		case "shell":
			_ = req.Reply(true, nil)
			s.spawn(func() { ssh.DiscardRequests(reqs) })
			_, _ = io.Copy(ch, ch) // эхо: всё, что пришло в PTY, возвращается
			return
		case "subsystem":
			// Строка SSH на проводе кодируется как строка SFTP.
			if string(req.Payload) != string(fxpStr("sftp")) {
				_ = req.Reply(false, nil)
				continue
			}
			_ = req.Reply(true, nil)
			s.spawn(func() { ssh.DiscardRequests(reqs) })
			s.serveSFTP(ch)
			return
		default:
			_ = req.Reply(false, nil)
		}
	}
}

// serveSFTP — минимальная подсистема sftp v3 без файловой системы: INIT →
// VERSION, REALPATH → NAME "/", остальное → STATUS OK. Зависающий запрос
// (s.stall) сервер держит и отвечает позже — уже после Kill клиента.
func (s *standServer) serveSFTP(ch ssh.Channel) {
	for {
		typ, id, ok := readFxp(ch)
		if !ok {
			return
		}
		held := false
		var reply []byte
		switch typ {
		case sftpInit:
			reply = fxpPacket(sftpVersion, fxpU32(3))
		case sftpRealpath:
			held = s.stall.hold()
			reply = fxpPacket(sftpName, fxpU32(id), fxpU32(1), fxpStr("/"), fxpStr("/"), fxpU32(0))
		default:
			reply = fxpPacket(sftpStatus, fxpU32(id), fxpU32(sftpOK))
		}
		_, err := ch.Write(reply)
		if held {
			close(s.stall.served)
		}
		if err != nil {
			return // канал закрыт клиентом: поздний ответ некуда отправлять
		}
	}
}

// readFxp читает пакет SFTP и возвращает тип и id запроса (для INIT
// вместо id — версия протокола).
func readFxp(r io.Reader) (typ byte, id uint32, ok bool) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, 0, false
	}
	size := binary.BigEndian.Uint32(head[:])
	if size == 0 || size > 1<<16 {
		return 0, 0, false
	}
	pkt := make([]byte, size)
	if _, err := io.ReadFull(r, pkt); err != nil {
		return 0, 0, false
	}
	if len(pkt) >= 5 {
		id = binary.BigEndian.Uint32(pkt[1:5])
	}
	return pkt[0], id, true
}

// fxpPacket собирает пакет SFTP: длина, тип, поля.
func fxpPacket(typ byte, fields ...[]byte) []byte {
	size := 1
	for _, f := range fields {
		size += len(f)
	}
	pkt := binary.BigEndian.AppendUint32(nil, uint32(size))
	pkt = append(pkt, typ)
	for _, f := range fields {
		pkt = append(pkt, f...)
	}
	return pkt
}

func fxpU32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

func fxpStr(s string) []byte { return append(fxpU32(uint32(len(s))), s...) }

// standAwait ждёт значение из канала не дольше standTimeout.
func standAwait[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(standTimeout):
		var zero T
		t.Fatalf("таймаут: %s", what)
		return zero
	}
}

// Зависший SFTP не затрагивает PTY: Kill возвращается, не дожидаясь
// ответа сервера; эхо работает до и после; тот же SSH открывает новый
// SFTP-канал; поздний ответ брошенного запроса не выглядит успехом.
func TestSFTPKillKeepsPTYAlive(t *testing.T) {
	srv := startStand(t)
	var sess *Session
	t.Cleanup(func() {
		srv.stall.release() // сервер не должен остаться в зависании
		if sess != nil {
			_ = sess.Close()
		}
		srv.stop(t)
	})

	// Сессия открыта в обход known_hosts и путей окружения: ключ хоста
	// закреплён явно. Наблюдателя контекста нет — stop закроет только Close.
	conn, err := net.DialTimeout("tcp", srv.listener.Addr().String(), standTimeout)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(standTimeout))
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, "stand", &ssh.ClientConfig{
		User:            "stand",
		Auth:            []ssh.AuthMethod{ssh.Password("stand")},
		HostKeyCallback: ssh.FixedHostKey(srv.hostKey),
	})
	if err != nil {
		_ = conn.Close()
		t.Fatalf("рукопожатие стенда: %v", err)
	}
	client := ssh.NewClient(sshConn, chans, reqs)
	sess, err = newSession(context.Background(), client, make(chan struct{}), 80, 24)
	if err != nil {
		_ = client.Close()
		t.Fatalf("сессия PTY стенда: %v", err)
	}
	_ = conn.SetDeadline(time.Time{})

	// Вывод PTY читает одна горутина: эхо проверяется с таймаутом,
	// после Close поток заканчивается io.EOF (ptyErr).
	ptyOut := make(chan []byte, 16)
	ptyErr := make(chan error, 1)
	srv.spawn(func() {
		defer close(ptyOut)
		buf := make([]byte, 256)
		for {
			n, err := sess.Read(buf)
			if n > 0 {
				ptyOut <- bytes.Clone(buf[:n])
			}
			if err != nil {
				ptyErr <- err
				return
			}
		}
	})
	var echoed strings.Builder // только в горутине теста
	echo := func(text string) {
		t.Helper()
		if _, err := sess.Write([]byte(text)); err != nil {
			t.Fatalf("запись %q в PTY: %v", text, err)
		}
		timer := time.NewTimer(standTimeout)
		defer timer.Stop()
		for !strings.Contains(echoed.String(), text) {
			select {
			case chunk, ok := <-ptyOut:
				if !ok {
					t.Fatalf("вывод PTY закончился до эха %q: %v", text, <-ptyErr)
				}
				echoed.Write(chunk)
			case <-timer.C:
				t.Fatalf("PTY не вернул эхо %q, вывод: %q", text, echoed.String())
			}
		}
	}
	echo("before-kill")

	// Канал SFTP на том же соединении: INIT/VERSION прошли, запрос отвечает.
	hung, err := sess.OpenSFTP()
	if err != nil {
		t.Fatalf("открытие SFTP: %v", err)
	}
	if wd, err := hung.Client().Getwd(); err != nil || wd != "/" {
		t.Fatalf("запрос SFTP до зависания: %q, %v", wd, err)
	}

	// Следующий запрос сервер принимает и молчит.
	srv.stall.arm()
	stalled := make(chan error, 1)
	srv.spawn(func() {
		_, err := hung.Client().Getwd()
		stalled <- err
	})
	standAwait(t, srv.stall.held, "сервер не принял запрос SFTP")
	select {
	case err := <-stalled:
		t.Fatalf("запрос завершился без ответа сервера: %v", err)
	default:
	}

	// Kill возвращается, пока сервер молчит (release ещё не вызван):
	// ответа он не ждёт.
	killed := make(chan struct{})
	srv.spawn(func() {
		hung.Kill()
		close(killed)
	})
	standAwait(t, killed, "Kill ждёт ответа сервера")
	if !hung.Dead() {
		t.Error("после Kill канал не отмечен остановленным")
	}
	echo("after-kill")

	// Тот же SSH открывает новый SFTP-канал, запрос по нему отвечает.
	fresh, err := sess.OpenSFTP()
	if err != nil {
		t.Fatalf("открытие SFTP после Kill: %v", err)
	}
	if wd, err := fresh.Client().Getwd(); err != nil || wd != "/" {
		t.Fatalf("запрос SFTP после Kill: %q, %v", wd, err)
	}

	// Поздний ответ сервера: брошенный запрос завершается, но не успехом;
	// PTY и новый канал это не затрагивает.
	srv.stall.release()
	standAwait(t, srv.stall.served, "сервер не отправил поздний ответ")
	err = standAwait(t, stalled, "брошенный запрос не завершился после позднего ответа")
	if err == nil {
		t.Fatal("брошенный запрос принял поздний ответ за успех")
	}
	t.Logf("брошенный запрос завершился: %v", err)
	echo("after-late-reply")
	if wd, err := fresh.Client().Getwd(); err != nil || wd != "/" {
		t.Fatalf("запрос SFTP после позднего ответа: %q, %v", wd, err)
	}

	// Close освобождает всё: вывод PTY кончается io.EOF, Wait возвращает
	// nil, SFTP-канал не переживает сессию, горутины стенда выходят (srv.stop).
	_ = sess.Close()
	if err := standAwait(t, ptyErr, "Read не вернулся после Close"); !errors.Is(err, io.EOF) {
		t.Fatalf("после Close Read вернул %v, ожидали io.EOF", err)
	}
	waited := make(chan error, 1)
	srv.spawn(func() { waited <- sess.Wait() })
	if err := standAwait(t, waited, "Wait не вернулся после Close"); err != nil {
		t.Fatalf("после Close Wait вернул %v, ожидали nil", err)
	}
	afterClose := make(chan error, 1)
	srv.spawn(func() {
		_, err := fresh.Client().Getwd()
		afterClose <- err
	})
	if err := standAwait(t, afterClose, "запрос SFTP не вернулся после Close сессии"); err == nil {
		t.Error("SFTP-канал пережил Close сессии")
	}
}
