// Package sshterm реализует SSH-ядро TermFlock: одно
// подключение с PTY xterm-256color и оболочкой, аутентификация паролем,
// приватным ключом, системным SSH-агентом или keyboard-interactive
// (плюс MFA), строгая проверка ключа сервера по known_hosts.
// SFTP по запросу открывается вторым каналом того же соединения.
//
// Мост Wails вызывает Open и перекачивает данные между xterm.js и
// *Session: Read до io.EOF, Write — ввод, Wait — результат, Close —
// завершение.
package sshterm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	dialTimeout      = 10 * time.Second // установка TCP-соединения
	handshakeTimeout = 2 * time.Minute  // обмен ключами и аутентификация: человек успевает подтвердить ключ и ввести пароль
)

const (
	defaultPort = 22
	defaultCols = 80
	defaultRows = 24
	maxTermDim  = 4096 // предел колонок/строк: защита от мусорных значений
	termType    = "xterm-256color"
)

// Config задаёт подключение и начальный размер терминала.
type Config struct {
	Host string // адрес: DNS-имя, IPv4 или IPv6 без порта
	User string // имя пользователя на сервере
	Port int    // порт; 0 — стандартный 22
	Cols int    // колонки PTY; 0 — 80
	Rows int    // строки PTY; 0 — 24

	// Auth — метод аутентификации: "" или "password" — пароль (как
	// раньше), "key" — приватный ключ из KeyPath, "agent" — системный
	// SSH-агент, "interactive" — только keyboard-interactive.
	Auth string
	// KeyPath — путь к локальному файлу приватного ключа (Auth="key").
	KeyPath string
	// MFA добавляет keyboard-interactive вторым методом к выбранному;
	// для Auth="interactive" не дублирует его.
	MFA bool
}

// Prompts — обратные вызовы UI для интерактивных шагов.
type Prompts struct {
	// Trust спрашивает, доверять ли новому ключу сервера: алгоритм
	// (например "ssh-ed25519") и отпечаток вида "SHA256:...". Вызывается
	// только когда ключ отсутствует в known_hosts; true — сохранить ключ
	// и продолжить подключение.
	Trust func(algorithm, fingerprint string) (bool, error)

	// Password запрашивает пароль. Вызывается после успешной проверки
	// ключа сервера; значение не сохраняется и не логируется.
	Password func() (string, error)

	// Passphrase запрашивает парольную фразу зашифрованного приватного
	// ключа (Auth="key"). Тоже вызывается только после проверки ключа
	// сервера; значение не сохраняется и не логируется.
	Passphrase func() (string, error)

	// Challenge отвечает на запросы keyboard-interactive (Auth=
	// "interactive" или MFA): name и instruction — заголовки сервера,
	// questions — вопросы, echo[i] — показывать ли ввод ответа i.
	// Должна вернуть по одному ответу на каждый вопрос.
	Challenge func(name, instruction string, questions []string, echo []bool) ([]string, error)
}

// ErrAuthFailed — сервер отклонил аутентификацию (обычно неверный пароль).
var ErrAuthFailed = errors.New("аутентификация не пройдена")

// Open подключается к серверу, проверяет ключ сервера по known_hosts,
// выделяет PTY и запускает оболочку. При ошибке соединение закрыто.
//
// ctx прерывает подключение (включая рукопожатие) и всю сессию. Причины
// отказов различаются через errors.Is: ErrAuthFailed, ErrHostKeyChanged,
// ErrHostKeyRevoked, ErrUntrusted.
func Open(ctx context.Context, cfg Config, prompts Prompts) (*Session, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	host, port, cols, rows, err := cfg.normalize()
	if err != nil {
		return nil, err
	}
	// Сборка методов аутентификации до соединения: неверные настройки и
	// недоступный агент отклоняются без подключения к серверу.
	methods, agentConn, err := buildAuthMethods(ctx, cfg, prompts, dialAgent)
	if err != nil {
		return nil, err
	}
	// Соединение агента нужно только в рукопожатии: закрываем при любом
	// выходе из Open, включая успешный.
	if agentConn != nil {
		defer agentConn.Close()
		// Таймаут SSH-сокета не ограничивает ожидание ответа агента.
		_ = agentConn.SetDeadline(time.Now().Add(dialTimeout + handshakeTimeout))
	}
	userFile, appFile := defaultKnownHostsFiles()
	checker, err := newHostKeyChecker(userFile, appFile, prompts.Trust)
	if err != nil {
		return nil, err
	}

	addr := net.JoinHostPort(host, strconv.Itoa(port))

	conn, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, connectError(ctx, "подключение к "+addr, err)
	}

	// Отмена контекста обрывает соединение немедленно — и в рукопожатии
	// (закрытый сокет разблокирует обмен), и позже, во время сессии.
	// Агент закрывается заодно: это разблокирует зависший запрос ключей.
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
			if agentConn != nil {
				agentConn.Close()
			}
		case <-stop:
		}
	}()

	// ClientConfig.Timeout покрывает только TCP-дайл, поэтому дедлайн
	// рукопожатия ставим на самом соединении.
	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))

	// Пароль, фраза ключа и ответы MFA запрашиваются библиотекой после
	// проверки ключа сервера: рукопожатие идёт до аутентификации.
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, addr, &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            methods,
		HostKeyCallback: checker.check,
	})
	if err != nil {
		close(stop)
		conn.Close()
		return nil, handshakeError(ctx, cfg, err)
	}
	// После аутентификации сервер ещё должен подтвердить канал, PTY и shell.
	_ = conn.SetDeadline(time.Now().Add(dialTimeout))
	client := ssh.NewClient(sshConn, chans, reqs)

	s, err := newSession(ctx, client, stop, cols, rows)
	if err != nil {
		close(stop)
		client.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return s, nil
}

// Session — активная сессия с удалённой оболочкой.
//
// Read возвращает объединённый вывод (stdout и stderr без потерь) и
// io.EOF после его конца. Write отправляет ввод с клавиатуры. Resize
// меняет размеры PTY. Wait возвращает результат оболочки, когда весь
// вывод потреблён Read (или после Close). Close завершает сессию и
// соединение, идемпотентен и не зависает: после него Read даёт io.EOF,
// а Wait — nil. Методы можно вызывать из разных горутин; блокирующий
// Write при переполнении окна удалённого канала — норма.
type Session struct {
	sess   *ssh.Session
	client *ssh.Client

	stdin io.WriteCloser
	outR  *io.PipeReader
	outW  *io.PipeWriter

	ctx       context.Context
	stop      chan struct{} // останавливает наблюдателя контекста
	done      chan struct{} // закрывается по завершении сессии
	waitErr   error
	closed    atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

// newSession выделяет PTY, запускает оболочку и подключает потоки вывода.
func newSession(ctx context.Context, client *ssh.Client, stop chan struct{}, cols, rows int) (*Session, error) {
	sess, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("сессия: %w", err)
	}

	// Ввод идёт через StdinPipe: x/crypto/ssh закрывает его по завершении
	// сессии, что разблокирует зависший Write.
	stdin, err := sess.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("сессия: %w", err)
	}

	outR, outW := io.Pipe()
	// stdout и stderr сливаются в один поток: io.Pipe сериализует
	// параллельные записи, данные не теряются и не рвутся внутри блока.
	sess.Stdout, sess.Stderr = outW, outW

	// Режимы по умолчанию: эхо ввода делает удалённый PTY, xterm.js
	// локально не эхоет.
	if err := sess.RequestPty(termType, rows, cols, nil); err != nil {
		outW.Close()
		return nil, fmt.Errorf("запрос PTY: %w", err)
	}
	if err := sess.Shell(); err != nil {
		outW.Close()
		return nil, fmt.Errorf("запуск оболочки: %w", err)
	}

	s := &Session{
		sess:   sess,
		client: client,
		stdin:  stdin,
		outR:   outR,
		outW:   outW,
		ctx:    ctx,
		stop:   stop,
		done:   make(chan struct{}),
	}
	go s.monitor()
	return s, nil
}

// monitor дожидается конца сессии, даёт читателю io.EOF и запоминает
// результат для Wait.
func (s *Session) monitor() {
	// Wait возвращает управление только после доставки всего вывода в
	// outW, поэтому закрываем поток уже без потерь.
	err := s.sess.Wait()
	if s.closed.Load() {
		err = nil // разрыв инициировал Close — это не ошибка
	} else if ctxErr := s.ctx.Err(); ctxErr != nil && err != nil {
		err = ctxErr // соединение оборвал контекст
	}
	s.waitErr = err
	s.outW.Close() // EOF для Read; снимает блокировки копирования
	close(s.done)
}

// Read читает объединённый вывод; после конца потока возвращает io.EOF.
func (s *Session) Read(p []byte) (int, error) {
	return s.outR.Read(p)
}

// Write отправляет ввод удалённой оболочке.
func (s *Session) Write(p []byte) (int, error) {
	return s.stdin.Write(p)
}

// Resize сообщает оболочке новые размеры терминала.
func (s *Session) Resize(cols, rows int) error {
	if cols < 1 || cols > maxTermDim || rows < 1 || rows > maxTermDim {
		return fmt.Errorf("недопустимый размер терминала: %d×%d", cols, rows)
	}
	return s.sess.WindowChange(rows, cols)
}

// Wait дожидается завершения оболочки и возвращает его результат.
func (s *Session) Wait() error {
	<-s.done
	return s.waitErr
}

// SFTPClient — открытый SFTP-канал одного SSH-соединения. Client — клиент
// для файловых операций; Kill останавливает только этот канал, не трогая
// PTY; Dead сообщает, что канал остановлен; Finished — что его ресурсы
// действительно освобождены; Active — время последнего байта транспорта
// (для детектирования простоя сети).
//
// Канал возвращается и вместе с ошибкой OpenSFTP, если отказ наступил уже
// после открытия SSH-канала: такой канал остановлен (Dead), но держит
// горутины, пока peer не подтвердит закрытие, поэтому владелец считает его
// зависшим до Finished — иначе неподтверждённые отказы накапливаются.
type SFTPClient struct {
	client   *sftp.Client // nil, пока SFTP-обмен не состоялся
	pipe     *sftpPipe
	ch       ssh.Channel   // канал подсистемы sftp, не PTY-канал
	closed   chan struct{} // закрывается, когда SSH-канал закрыт со стороны peer или соединение оборвано
	killOnce sync.Once
}

// Client возвращает SFTP-клиент канала.
func (c *SFTPClient) Client() *sftp.Client { return c.client }

// Kill принудительно останавливает канал, не трогая PTY и SSH-соединение.
// Транспорт начинает вести себя как оборванный: новые чтения pkg/sftp дают
// io.EOF, записи и Close — ошибку, поэтому операция больше не может
// отправить на сервер ничего нового. Уже выполняющийся обмен так не
// прервать — он завершится, когда peer ответит или соединение закроется.
//
// Kill ничего не ждёт. Закрытие SSH-канала — это запись в соединение,
// которая может блокировать на молчащем peer, а Channel.Close не
// разблокирует локальный Read без ответа peer. Поэтому close-сообщение
// уходит в фон и только один раз: повторные вызовы ничего не запускают.
func (c *SFTPClient) Kill() {
	c.pipe.kill()
	c.killOnce.Do(func() { go c.ch.Close() })
}

// Dead — канал уже был принудительно остановлен.
func (c *SFTPClient) Dead() bool { return c.pipe.killed.Load() }

// Finished — ресурсы канала освобождены: приёмная горутина pkg/sftp вышла,
// а SSH-канал закрыт — peer ответил на close-сообщение или соединение
// оборвалось. Одного EOF потоков мало: сервер может закончить передачу,
// не закрыв канал, и горутины канала останутся жить. Пока Finished не
// истинен, остановленный канал продолжает держать горутины и числится
// зависшим.
func (c *SFTPClient) Finished() bool {
	select {
	case <-c.closed:
		return c.pipe.finished()
	default:
		return false
	}
}

// Active — момент последнего успешного байта транспорта; нулевое время —
// байтов ещё не было.
func (c *SFTPClient) Active() time.Time { return c.pipe.active() }

// subsystemMsg — RFC 4254, раздел 6.5.
type subsystemMsg struct{ Subsystem string }

// OpenSFTP opens a subsystem, never another transport or an interactive shell.
// Closing or killing the returned channel does not close the PTY: the
// subsystem runs on a private session of the same connection.
// Session.Close ends both. The client talks through a controllable pipe, so
// Kill can stop it even when the peer stops replying.
//
// Канал открывается напрямую через OpenChannel, а не через ssh.Session:
// Session.Wait без Shell/exec не работает («session not started»), а поток
// запросов канала — единственное, что x/crypto закрывает ровно при
// подтверждённом закрытии. Открытие не прерывается по отдельности: пока
// сервер не подтвердил канал, подсистему и версию SFTP, вызов ждёт его
// ответа.
//
// Если отказ наступил после открытия SSH-канала, вместе с ошибкой
// возвращается остановленный канал: он остаётся зависшим, пока peer не
// подтвердит закрытие, и должен быть учтён владельцем до Finished.
func (s *Session) OpenSFTP() (*SFTPClient, error) {
	ch, requests, err := s.client.OpenChannel("session", nil)
	if err != nil {
		return nil, err
	}
	// Канал сам читает и пишет; Close стороны записи — это EOF, а не
	// закрытие канала (как sessionStdin в x/crypto/ssh).
	c := &SFTPClient{
		pipe:   &sftpPipe{read: ch, write: channelStdin{ch}, done: make(chan struct{})},
		ch:     ch,
		closed: make(chan struct{}),
	}
	go c.watch(requests)
	ok, err := ch.SendRequest("subsystem", true, ssh.Marshal(subsystemMsg{Subsystem: "sftp"}))
	if err == nil && !ok {
		err = errors.New("ssh: subsystem request failed")
	}
	if err != nil {
		return c.fail(err)
	}
	// Расширенный поток sftp почти всегда пуст; сливаем его, чтобы
	// «болтливый» сервер не заполнил общее окно канала диагностикой — в
	// том числе до VERSION: иначе сервер застрянет на записи и рукопожатие
	// повиснет (в pkg/sftp stderr копируется до INIT). Горутина живёт до
	// EOF потока: сервер закончил передачу или закрыл канал. При отказе
	// дальше канал вернётся с ошибкой и учтён до SSH close, так что
	// горутина не остаётся без владельца.
	go func() { _, _ = io.Copy(io.Discard, ch.Stderr()) }()
	// Конвейер пакетов — внутри одной передачи, не между файлами.
	client, err := sftp.NewClientPipe(
		c.pipe, c.pipe,
		sftp.UseConcurrentWrites(true), sftp.MaxConcurrentRequestsPerFile(16),
	)
	if err != nil {
		return c.fail(err)
	}
	c.client = client
	return c, nil
}

// watch читает запросы канала, не давая им заполнить очередь, и выходит,
// когда x/crypto закрывает её: это происходит ровно при получении close от
// peer или при остановке мультиплексора (обрыв соединения). Никакой другой
// признак — ни EOF потоков, ни Wait ssh.Session — закрытие не подтверждает.
func (c *SFTPClient) watch(requests <-chan *ssh.Request) {
	ssh.DiscardRequests(requests)
	close(c.closed)
}

// fail останавливает канал, до которого OpenSFTP не дошёл, и возвращает его
// вместе с ошибкой: закрытие уходит в фоне, как в Kill, а канал остаётся
// зависшим, пока peer не подтвердит его.
func (c *SFTPClient) fail(err error) (*SFTPClient, error) {
	c.Kill()
	// Транспорта у такого канала не будет: отмечаем его остановленным.
	_ = c.pipe.Close()
	return c, err
}

// channelStdin — сторона записи SFTP-канала: Close заканчивает только
// запись (EOF); закрытие канала — задача Kill.
type channelStdin struct{ ch ssh.Channel }

func (w channelStdin) Write(p []byte) (int, error) { return w.ch.Write(p) }
func (w channelStdin) Close() error                { return w.ch.CloseWrite() }

// sftpPipe — транспорт SFTP-клиента поверх канала SSH. pkg/sftp читает и
// пишет только через него, поэтому kill имитирует обрыв канала без участия
// peer: чтения возвращают io.EOF, записи — ошибку закрытия. Уже вошедшее
// в канал SSH чтение kill не освобождает — только ответ peer или закрытие
// соединения. Каждый успешный байт отмечается для таймаута простоя сети.
type sftpPipe struct {
	read   io.Reader      // канал SSH: данные подсистемы
	write  io.WriteCloser // channelStdin: Close закрывает сторону записи
	killed atomic.Bool
	last   atomic.Int64  // UnixNano последнего успешного байта; 0 — байтов не было
	done   chan struct{} // закрывается в Close: транспорт pkg/sftp остановлен
	once   sync.Once
}

func (p *sftpPipe) Read(b []byte) (int, error) {
	if p.killed.Load() {
		return 0, io.EOF
	}
	n, err := p.read.Read(b)
	if n > 0 {
		p.last.Store(time.Now().UnixNano())
	}
	return n, err
}

func (p *sftpPipe) Write(b []byte) (int, error) {
	if p.killed.Load() {
		return 0, io.ErrClosedPipe
	}
	n, err := p.write.Write(b)
	if n > 0 {
		p.last.Store(time.Now().UnixNano())
	}
	return n, err
}

// Close вызывается транспортом pkg/sftp (conn.Close), когда его приёмная
// горутина вышла или клиент разрушается: удалённая сторона видит конец
// данных, а владелец канала — что транспорт остановлен.
func (p *sftpPipe) Close() error {
	p.once.Do(func() { close(p.done) })
	if p.killed.Load() {
		return io.ErrClosedPipe
	}
	return p.write.Close()
}

// kill включает «обрыв соединения»; повторные вызовы безвредны.
func (p *sftpPipe) kill() {
	p.killed.Store(true)
}

// finished — транспорт остановлен: pkg/sftp закрыл его (приёмная горутина
// вышла или клиент разрушается) либо канал не дошёл до SFTP-обмена.
func (p *sftpPipe) finished() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// active — время последнего байта; нулевое — байтов не было.
func (p *sftpPipe) active() time.Time {
	n := p.last.Load()
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}

// Close разрывает сессию и соединение. Повторные вызовы безвредны.
func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.closed.Store(true) // закрытие по желанию пользователя — не ошибка
		s.outW.Close()       // разблокирует копирование и даёт Read io.EOF
		s.closeErr = errors.Join(s.sess.Close(), s.client.Close())
		close(s.stop) // останавливаем наблюдателя контекста
	})
	return s.closeErr
}

// normalize проверяет конфигурацию и возвращает канонические значения.
func (cfg Config) normalize() (host string, port, cols, rows int, err error) {
	if cfg.Host == "" {
		return "", 0, 0, 0, errors.New("пустой адрес сервера")
	}
	host, err = canonicalHost(cfg.Host)
	if err != nil {
		return "", 0, 0, 0, err
	}
	if port = cfg.Port; port == 0 {
		port = defaultPort
	}
	if port < 1 || port > 65535 {
		return "", 0, 0, 0, fmt.Errorf("недопустимый порт: %d", cfg.Port)
	}
	if cols = cfg.Cols; cols == 0 {
		cols = defaultCols
	}
	if rows = cfg.Rows; rows == 0 {
		rows = defaultRows
	}
	if cols < 1 || cols > maxTermDim || rows < 1 || rows > maxTermDim {
		return "", 0, 0, 0, fmt.Errorf("недопустимый размер терминала: %d×%d", cfg.Cols, cfg.Rows)
	}
	if err := validUser(cfg.User); err != nil {
		return "", 0, 0, 0, err
	}
	return host, port, cols, rows, nil
}

// ValidateTarget checks a saved address without dialing or opening a key file.
func ValidateTarget(host, user string) error {
	if _, err := canonicalHost(host); err != nil {
		return errors.New("укажите IP или имя сервера без логина и порта")
	}
	return validUser(user)
}

// canonicalHost приводит адрес к виду, в котором он попадает в
// known_hosts: IP — каноническая запись, имя — нижний регистр (как
// OpenSSH).
func canonicalHost(host string) (string, error) {
	if ip := net.ParseIP(host); ip != nil {
		return ip.String(), nil
	}
	if !validHostname(host) {
		return "", fmt.Errorf("недопустимый адрес: %q", host)
	}
	return strings.ToLower(host), nil
}

// validHostname допускает только DNS-имена по RFC 1123: буквы, цифры,
// дефисы и точки. Пробелы, запятые, '*', '|', '!' и прочие символы,
// меняющие смысл записей known_hosts, отклоняются.
func validHostname(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			switch {
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-':
			default:
				return false
			}
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
	}
	return true
}

// validUser отклоняет пустые имена, управляющие символы и разделители.
func validUser(user string) error {
	if user == "" {
		return errors.New("пустое имя пользователя")
	}
	if len(user) > 64 {
		return errors.New("слишком длинное имя пользователя")
	}
	if strings.ContainsAny(user, " \t\r\n:@/\\") {
		return errors.New("недопустимое имя пользователя")
	}
	for _, r := range user {
		if r < 0x20 || r == 0x7f {
			return errors.New("недопустимое имя пользователя")
		}
	}
	return nil
}

// connectError оформляет ошибку установления TCP-соединения.
func connectError(ctx context.Context, what string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("подключение отменено: %w", ctxErr)
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return fmt.Errorf("превышено время подключения: %w", err)
	}
	return fmt.Errorf("%s: %w", what, err)
}

// handshakeError оформляет ошибку рукопожатия.
func handshakeError(ctx context.Context, cfg Config, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("подключение отменено: %w", ctxErr)
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return fmt.Errorf("превышено время рукопожатия: %w", err)
	}
	if errors.Is(err, ErrHostKeyChanged) {
		return fmt.Errorf("Вход заблокирован: %w. Сверьте ключ с администратором.", ErrHostKeyChanged)
	}
	if errors.Is(err, ErrHostKeyRevoked) {
		return fmt.Errorf("Вход заблокирован: %w. Обратитесь к администратору.", ErrHostKeyRevoked)
	}
	// В x/crypto нет типизированной ошибки неудачной аутентификации —
	// распознаём её по тексту пакета.
	if strings.Contains(err.Error(), "unable to authenticate") {
		return fmt.Errorf("%w: %s", ErrAuthFailed, authFailHint(cfg))
	}
	return fmt.Errorf("рукопожатие: %w", err)
}
