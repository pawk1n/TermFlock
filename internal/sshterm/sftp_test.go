package sshterm

// Сквозная проверка SFTP-канала на настоящем SSH: сервер и клиент
// x/crypto/ssh в одном процессе поверх соединения в памяти, подсистема
// sftp — настоящий сервер github.com/pkg/sftp с рабочим каталогом во
// временном каталоге.
// «Зависший peer» — это сервер, чьи ответы удержаны, или соединение, которое
// перестало читаться. Время детерминировано: пузырь testing/synctest
// двигает его, только когда все горутины заблокированы, поэтому проверки
// «Kill не ждёт» и «PTY жив» обходятся без sleep и таймаутов, а ушедшая
// горутина означает провал теста.

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Режимы подсистемы sftp на тестовом сервере.
const (
	subServe  int32 = iota // обслуживается сервером pkg/sftp
	subHold                // обслуживается, но ответы удерживает gate
	subSilent              // подтверждена, но на INIT сервер не отвечает
	subEOF                 // отвечает на INIT, заканчивает передачу и не закрывает канал
	subReject              // отказывает в подсистеме и не читает соединение до thaw
	subNoisy               // до VERSION пишет в stderr больше окна канала, затем обслуживается
)

// noiseSize — больше окна SSH-канала x/crypto (64 × 32 КиБ): без слива
// stderr сервер застрянет на записи и не дойдёт до VERSION.
const noiseSize = 3 << 20

// gate — удержание ответов сервера: пока закрыт, всё написанное копится, и
// клиент не получает ни байта — peer «молчит»; release выпускает всё.
type gate struct {
	mu    sync.Mutex
	open  bool
	queue [][]byte
	wmu   sync.Mutex // сериализует запись в канал: порядок байтов не меняется
	dst   io.Writer
}

func (g *gate) Write(p []byte) (int, error) {
	g.mu.Lock()
	g.queue = append(g.queue, bytes.Clone(p))
	g.mu.Unlock()
	return len(p), g.pump()
}

func (g *gate) pump() error {
	g.wmu.Lock()
	defer g.wmu.Unlock()
	for {
		g.mu.Lock()
		if !g.open || len(g.queue) == 0 {
			g.mu.Unlock()
			return nil
		}
		b := g.queue[0]
		g.queue = g.queue[1:]
		g.mu.Unlock()
		if _, err := g.dst.Write(b); err != nil {
			return err
		}
	}
}

// attach привязывает дверь к каналу подсистемы и открывает её: handshake
// проходит, удерживать начинают позже.
func (g *gate) attach(dst io.Writer) {
	g.mu.Lock()
	g.dst = dst
	g.open = true
	g.queue = nil
	g.mu.Unlock()
}

func (g *gate) hold() {
	g.mu.Lock()
	g.open = false
	g.mu.Unlock()
}

func (g *gate) release() error {
	g.mu.Lock()
	g.open = true
	g.mu.Unlock()
	return g.pump()
}

// gatedChannel — SSH-канал подсистемы, ответы которого идут через gate.
type gatedChannel struct {
	ssh.Channel
	gate *gate
}

func (c *gatedChannel) Write(p []byte) (int, error) { return c.gate.Write(p) }

// eofWriter — канал подсистемы, который после первого ответа (VERSION)
// заканчивает передачу, оставаясь открытым: EOF есть, подтверждения close нет.
type eofWriter struct {
	ssh.Channel
	once sync.Once
}

func (w *eofWriter) Write(p []byte) (int, error) {
	n, err := w.Channel.Write(p)
	if n > 0 {
		w.once.Do(func() { _ = w.CloseWrite() })
	}
	return n, err
}

// memConn — конец двунаправленного соединения в памяти с буфером, как у
// TCP: обе стороны успевают отправить свою версию SSH до того, как вторая
// начнёт читать (синхронный net.Pipe здесь взаимоблокируется). Ожидание —
// только на каналах, поэтому пузырь synctest считает его «durable».
type memConn struct {
	rx     chan []byte
	peer   *memConn
	closed chan struct{}
	once   sync.Once

	mu  sync.Mutex
	buf []byte // остаток последнего полученного куска
}

func memPipe() (a, b *memConn) {
	a = &memConn{rx: make(chan []byte, 1024), closed: make(chan struct{})}
	b = &memConn{rx: make(chan []byte, 1024), closed: make(chan struct{})}
	a.peer, b.peer = b, a
	return a, b
}

func (c *memConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	if len(c.buf) > 0 {
		n := copy(p, c.buf)
		c.buf = c.buf[n:]
		c.mu.Unlock()
		return n, nil
	}
	c.mu.Unlock()
	select {
	case b := <-c.rx:
		n := copy(p, b)
		c.mu.Lock()
		c.buf = b[n:]
		c.mu.Unlock()
		return n, nil
	case <-c.closed:
		return 0, io.EOF
	case <-c.peer.closed:
		return 0, io.EOF
	}
}

func (c *memConn) Write(p []byte) (int, error) {
	select {
	case <-c.closed:
		return 0, io.ErrClosedPipe
	case <-c.peer.closed:
		return 0, io.ErrClosedPipe
	case c.peer.rx <- bytes.Clone(p):
		return len(p), nil
	}
}

func (c *memConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func (*memConn) LocalAddr() net.Addr              { return memAddr{} }
func (*memConn) RemoteAddr() net.Addr             { return memAddr{} }
func (*memConn) SetDeadline(time.Time) error      { return nil }
func (*memConn) SetReadDeadline(time.Time) error  { return nil }
func (*memConn) SetWriteDeadline(time.Time) error { return nil }
func (memAddr) Network() string                   { return "mem" }
func (memAddr) String() string                    { return "mem" }

type memAddr struct{}

// freezableConn — серверный конец соединения, который можно «заморозить»:
// полученные байты больше не доходят до сервера, как при потере сети.
// Проверка стоит после чтения: мультиплексор SSH уже ждёт внутри Read, и
// заморозка должна удержать и данные, которые приедут позже.
type freezableConn struct {
	net.Conn
	mu     sync.Mutex
	frozen chan struct{}
}

func (c *freezableConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.mu.Lock()
	frozen := c.frozen
	c.mu.Unlock()
	if frozen != nil {
		<-frozen
	}
	return n, err
}

func (c *freezableConn) freeze() {
	c.mu.Lock()
	if c.frozen == nil {
		c.frozen = make(chan struct{})
	}
	c.mu.Unlock()
}

func (c *freezableConn) thaw() {
	c.mu.Lock()
	if c.frozen != nil {
		close(c.frozen)
		c.frozen = nil
	}
	c.mu.Unlock()
}

// testSSH — SSH-сервер и клиент в одном процессе: PTY с эхом и подсистема
// sftp в выбранном режиме.
type testSSH struct {
	sess       *Session
	root       string
	mode       atomic.Int32
	gate       *gate
	stop       chan struct{} // отпускает «молчащую» подсистему
	eofRelease chan struct{} // закрывается тестом: сервер в режиме subEOF закрывает канал
	eofOnce    sync.Once
	server     *freezableConn
	clientEnd  net.Conn // транспорт клиента: разрывается раньше Session.Close, как в handleTerminal
}

func newTestSSH(t *testing.T) *testSSH {
	t.Helper()
	h := &testSSH{root: t.TempDir(), stop: make(chan struct{}), gate: &gate{open: true}, eofRelease: make(chan struct{})}

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
			return &ssh.Permissions{}, nil
		},
	}
	cfg.AddHostKey(signer)

	serverEnd, clientEnd := memPipe()
	h.server = &freezableConn{Conn: serverEnd}
	h.clientEnd = clientEnd
	go func() {
		// Сам ServerConn не закрываем: очистка рвёт транспорт h.server, и его
		// горутины выходят так же, как при разрыве сети.
		_, chans, reqs, err := ssh.NewServerConn(h.server, cfg)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(reqs)
		for nc := range chans {
			if nc.ChannelType() != "session" {
				_ = nc.Reject(ssh.Prohibited, "")
				continue
			}
			ch, creqs, err := nc.Accept()
			if err != nil {
				return
			}
			go h.channel(ch, creqs)
		}
	}()

	cc, chans, reqs, err := ssh.NewClientConn(clientEnd, "test:22", &ssh.ClientConfig{
		User:            "u",
		Auth:            []ssh.AuthMethod{ssh.Password("p")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatalf("клиент SSH: %v", err)
	}
	go ssh.DiscardRequests(reqs)
	h.sess, err = newSession(t.Context(), ssh.NewClient(cc, chans, reqs), make(chan struct{}), 80, 24)
	if err != nil {
		t.Fatalf("сессия: %v", err)
	}
	t.Cleanup(func() {
		_ = h.sess.Close() // закрывает и клиентский транспорт
		h.releaseEOF()
		close(h.stop)
		h.server.thaw()
		h.server.Close()
	})
	return h
}

// releaseEOF разрешает серверу в режиме subEOF закрыть канал.
func (h *testSSH) releaseEOF() { h.eofOnce.Do(func() { close(h.eofRelease) }) }

// channel обслуживает один канал: PTY с эхом либо подсистему sftp.
func (h *testSSH) channel(nc ssh.Channel, reqs <-chan *ssh.Request) {
	for req := range reqs {
		switch req.Type {
		case "pty-req":
			_ = req.Reply(true, nil)
		case "shell":
			_ = req.Reply(true, nil)
			go io.Copy(nc, nc) // эхо: ввод возвращается в вывод
		case "subsystem":
			var sub struct{ Name string }
			if ssh.Unmarshal(req.Payload, &sub) != nil || sub.Name != "sftp" {
				_ = req.Reply(false, nil)
				continue
			}
			if h.mode.Load() == subReject {
				// Отказ без подтверждения закрытия: соединение сервера
				// замораживается до ответа, иначе мультиплексор может
				// прочитать close клиента раньше заморозки.
				h.server.freeze()
				_ = req.Reply(false, nil)
				continue
			}
			_ = req.Reply(true, nil)
			if h.mode.Load() == subNoisy {
				h.floodStderr(nc)
			}
			h.subsystem(nc)
			return
		default:
			_ = req.Reply(false, nil)
		}
	}
}

// floodStderr пишет в расширенный поток канала больше окна канала.
func (h *testSSH) floodStderr(nc ssh.Channel) {
	buf := make([]byte, 32<<10)
	for left := noiseSize; left > 0; {
		n := min(left, len(buf))
		if _, err := nc.Stderr().Write(buf[:n]); err != nil {
			return
		}
		left -= n
	}
}

func (h *testSSH) subsystem(nc ssh.Channel) {
	var rwc io.ReadWriteCloser = nc
	if h.mode.Load() == subHold {
		h.gate.attach(nc)
		rwc = &gatedChannel{Channel: nc, gate: h.gate}
	}
	switch h.mode.Load() {
	case subSilent:
		<-h.stop // не читает INIT и ничего не пишет
	case subEOF:
		// Рукопожатие проходит, затем сервер заканчивает передачу и
		// держит канал открытым, пока тест не разрешит закрыть.
		server, err := sftp.NewServer(&eofWriter{Channel: nc}, sftp.WithServerWorkingDirectory(h.root))
		if err == nil {
			_ = server.Serve() // до EOF клиента
		}
		<-h.eofRelease
		_ = nc.Close()
	default:
		server, err := sftp.NewServer(rwc, sftp.WithServerWorkingDirectory(h.root))
		if err == nil {
			_ = server.Serve()
		}
	}
}

// echo пишет в PTY и ждёт того же в выводе: терминал работает.
func (h *testSSH) echo(t *testing.T, s string) {
	t.Helper()
	written := make(chan error, 1)
	go func() {
		_, err := h.sess.Write([]byte(s))
		written <- err
	}()
	buf := make([]byte, len(s))
	if _, err := io.ReadFull(h.sess, buf); err != nil {
		t.Fatalf("чтение PTY: %v", err)
	}
	if string(buf) != s {
		t.Fatalf("эхо PTY: %q, ожидали %q", buf, s)
	}
	if err := <-written; err != nil {
		t.Fatalf("запись в PTY: %v", err)
	}
}

func (h *testSSH) seed(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.root, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// listHello открывает каталог сервера через канал и ищет в нём hello.txt.
func listHello(t *testing.T, ch *SFTPClient) {
	t.Helper()
	wd, err := ch.Client().Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	entries, err := ch.Client().ReadDir(wd)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, e := range entries {
		if e.Name() == "hello.txt" {
			return
		}
	}
	t.Fatalf("hello.txt нет в %s: %v", wd, entries)
}

// Здоровый канал: настоящий обмен с подсистемой, PTY работает до, во время
// и после; живой канал не считается остановленным.
func TestSFTPChannelServesAlongsidePTY(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestSSH(t)
		h.seed(t, "hello.txt", "hello")
		h.echo(t, "pwd\n")

		ch, err := h.sess.OpenSFTP()
		if err != nil {
			t.Fatalf("OpenSFTP: %v", err)
		}
		listHello(t, ch)
		if ch.Dead() || ch.Finished() {
			t.Fatal("работающий канал не может быть остановленным или освобождённым")
		}
		if ch.Active().IsZero() {
			t.Fatal("активность обмена не отмечена")
		}
		h.echo(t, "ls\n")
	})
}

// Зависший обмен на живом соединении: сервер получил запрос, но ответ
// удержан. Kill возвращается сразу и не запускает ничего повторно; PTY
// продолжает работать; новая операция открывается на новом канале; а
// остановленный освобождается, как только peer закрывает его в ответ на
// close-сообщение.
func TestSFTPKillHungChannelKeepsPTYAndFrees(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestSSH(t)
		h.seed(t, "hello.txt", "hello")

		h.mode.Store(subHold)
		hung, err := h.sess.OpenSFTP() // handshake прошёл: дверь ещё открыта
		if err != nil {
			t.Fatalf("OpenSFTP: %v", err)
		}
		h.gate.hold()
		blocked := make(chan error, 1)
		go func() {
			_, err := hung.Client().Getwd()
			blocked <- err
		}()
		synctest.Wait() // запрос отправлен, ответ удержан — обмен завис
		select {
		case err := <-blocked:
			t.Fatalf("обмен не должен был завершиться: %v", err)
		default:
		}

		hung.Kill()
		hung.Kill() // идемпотентен: без паники, без повторного закрытия
		hung.Kill()
		if !hung.Dead() {
			t.Fatal("канал должен считаться остановленным")
		}
		if hung.Finished() {
			t.Fatal("сразу после Kill транспорт ещё не освобождён")
		}
		synctest.Wait()
		h.echo(t, "echo alive\n") // PTY не задет
		if !hung.Finished() {
			t.Fatal("живой peer закрывает канал в ответ на close-сообщение — транспорт должен освободиться")
		}
		if err := <-blocked; !errors.Is(err, sftp.ErrSSHFxConnectionLost) {
			t.Fatalf("зависший обмен: %v, ожидали ErrSSHFxConnectionLost", err)
		}

		h.mode.Store(subServe)
		fresh, err := h.sess.OpenSFTP()
		if err != nil {
			t.Fatalf("OpenSFTP после Kill: %v", err)
		}
		listHello(t, fresh)
		if fresh == hung || fresh.Dead() {
			t.Fatal("новая операция должна открыться на новом канале")
		}
	})
}

// Мёртвый peer: сеть пропала, close-сообщение остаётся без ответа.
// Освободить канал нельзя, но Kill всё равно не ждёт, а разрыв соединения
// (закрытие вкладки) освобождает всё.
func TestSFTPKillDeadPeerFreedByTransportDrop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestSSH(t)
		h.mode.Store(subHold)
		hung, err := h.sess.OpenSFTP()
		if err != nil {
			t.Fatalf("OpenSFTP: %v", err)
		}
		h.gate.hold()
		blocked := make(chan error, 1)
		go func() {
			_, err := hung.Client().Getwd()
			blocked <- err
		}()
		synctest.Wait()
		h.server.freeze() // «сеть пропала»: сервер больше не читает

		hung.Kill()
		synctest.Wait()
		if hung.Finished() {
			t.Fatal("мёртвый peer не освобождает канал")
		}
		select {
		case err := <-blocked:
			t.Fatalf("обмен не должен был завершиться: %v", err)
		default:
		}

		h.clientEnd.Close() // как отмена контекста потока: транспорт рвётся первым
		if err := h.sess.Close(); err == nil {
			t.Log("Session.Close на разорванном транспорте вернул nil")
		}
		synctest.Wait()
		if !hung.Finished() {
			t.Fatal("разрыв соединения должен освободить остановленный канал")
		}
		if err := <-blocked; !errors.Is(err, sftp.ErrSSHFxConnectionLost) {
			t.Fatalf("зависший обмен: %v, ожидали ErrSSHFxConnectionLost", err)
		}
	})
}

// Сервер подтвердил подсистему, но не отвечает на INIT: OpenSFTP ждёт его
// ответа и по отдельности не прерывается. PTY работает, пока он висит, а
// закрытие соединения освобождает горутину.
func TestSFTPOpenSilentServerReleasedByClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestSSH(t)
		h.mode.Store(subSilent)
		opened := make(chan error, 1)
		go func() {
			_, err := h.sess.OpenSFTP()
			opened <- err
		}()
		synctest.Wait()
		select {
		case err := <-opened:
			t.Fatalf("OpenSFTP не должен был вернуться: %v", err)
		default:
		}
		h.echo(t, "still here\n")

		h.clientEnd.Close()
		_ = h.sess.Close()
		synctest.Wait()
		select {
		case err := <-opened:
			if err == nil {
				t.Fatal("OpenSFTP на молчащем сервере должен закончиться ошибкой")
			}
		default:
			t.Fatal("закрытие соединения не освободило OpenSFTP")
		}
	})
}

// EOF обоих потоков без ответа на close не освобождает канал: сервер
// закончил передачу, транспорт pkg/sftp остановлен, но SSH-канал и его
// горутины живы — канал остаётся зависшим, пока сервер не закроет его.
func TestSFTPFinishedNeedsCloseNotEOF(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestSSH(t)
		h.mode.Store(subEOF)
		ch, err := h.sess.OpenSFTP()
		if err != nil {
			t.Fatalf("OpenSFTP: %v", err)
		}
		synctest.Wait() // EOF дошёл, pkg/sftp остановил транспорт
		if !ch.pipe.finished() {
			t.Fatal("транспорт pkg/sftp должен был остановиться по EOF сервера")
		}
		if ch.Finished() {
			t.Fatal("EOF без подтверждения close не освобождает канал")
		}
		h.echo(t, "pty\n") // PTY не задет

		h.releaseEOF() // сервер подтвердил закрытие
		synctest.Wait()
		if !ch.Finished() {
			t.Fatal("закрытие канала сервером должно освободить остановленный канал")
		}
	})
}

// Сервер отказал в подсистеме и не подтверждает закрытие (не читает
// соединение): OpenSFTP возвращает ошибку вместе с остановленным каналом,
// и тот остаётся зависшим, пока peer не ответит на close. Открытие не
// блокируется на закрытии, PTY не задет.
func TestSFTPOpenRejectedKeepsChannelUntilCloseConfirmed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestSSH(t)
		h.mode.Store(subReject)
		ch, err := h.sess.OpenSFTP()
		if err == nil || err.Error() != "ssh: subsystem request failed" {
			t.Fatalf("OpenSFTP на отказе: %v", err)
		}
		if ch == nil {
			t.Fatal("канал, не дошедший до SFTP, должен вернуться для учёта")
		}
		if !ch.Dead() || ch.Client() != nil {
			t.Fatalf("вернувшийся с ошибкой канал должен быть остановлен: dead=%v client=%v", ch.Dead(), ch.Client())
		}
		synctest.Wait() // close-сообщение отправлено, ответа нет
		if ch.Finished() {
			t.Fatal("peer не подтвердил закрытие — канал ещё держится")
		}

		h.server.thaw() // сервер снова читает и отвечает на close
		synctest.Wait()
		if !ch.Finished() {
			t.Fatal("подтверждение закрытия должно освободить канал отказа")
		}
		h.echo(t, "alive\n")

		h.mode.Store(subServe)
		h.seed(t, "hello.txt", "hello")
		fresh, err := h.sess.OpenSFTP()
		if err != nil {
			t.Fatalf("OpenSFTP после отказа: %v", err)
		}
		listHello(t, fresh)
	})
}

// Диагностика сервера в stderr до VERSION не мешает рукопожатию:
// расширенный поток сливается до INIT, иначе «болтливый» сервер заполнит
// общее окно канала, застрянет на записи и открытие повиснет (в pkg/sftp
// stderr копируется до sendInit).
func TestSFTPOpenDrainsStderrBeforeVersion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestSSH(t)
		h.seed(t, "hello.txt", "hello")
		h.mode.Store(subNoisy)
		var ch *SFTPClient
		opened := make(chan error, 1)
		go func() {
			var err error
			ch, err = h.sess.OpenSFTP()
			opened <- err
		}()
		synctest.Wait()
		select {
		case err := <-opened:
			if err != nil {
				t.Fatalf("OpenSFTP: %v", err)
			}
		default:
			t.Fatal("диагностика до VERSION заполнила окно канала: открытие повисло")
		}
		listHello(t, ch)
	})
}
