package main

// Тесты sftpWorker — регрессия TermFlock 0.3.7. Зависший SFTP здесь
// настоящий: клиент github.com/pkg/sftp общается по net.Pipe с настоящим
// сервером того же пакета, а «молчание peer» — это удержанные ответы
// сервера после заданного запроса (чтение, запись, открытие, закрытие).
// Операция реально блокируется внутри pkg/sftp, а worker возвращает
// управление, не трогая ничего, кроме SFTP-канала.
//
// Всё идёт в пузыре testing/synctest: время движется, только когда все
// горутины заблокированы, поэтому льготное время и простой сети наступают
// мгновенно и детерминированно, без sleep и таймаутов ожидания; горутина,
// которая не вышла к концу теста, проваливает его.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pkg/sftp"
	"github.com/wailsapp/wails/v3/pkg/application"
	"termflock/internal/sshterm"
)

// Типы запросов SFTP v3, после которых стенд удерживает ответы сервера.
const (
	reqOpen     = 3  // SSH_FXP_OPEN
	reqClose    = 4  // SSH_FXP_CLOSE
	reqRead     = 5  // SSH_FXP_READ
	reqWrite    = 6  // SSH_FXP_WRITE
	reqRealpath = 16 // SSH_FXP_REALPATH
)

// Тайминги worker в тестах.
const (
	gracePeriod = 50 * time.Millisecond
	idleLimit   = 100 * time.Millisecond
	pollPeriod  = 10 * time.Millisecond
)

// frameProbe — общая часть кадров файловой панели.
type frameProbe struct {
	Type string `json:"type"`
	ID   int    `json:"id"`
}

// fakeStream — «фронтенд» вкладки: запоминает кадры в порядке отправки.
type fakeStream struct {
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	frames  [][]byte
	sendErr error // SendJSON: поток сломан
	tryErr  error // TrySend: транспорт переполнен
	dropped int   // отброшенные кадры прогресса
}

func newFakeStream() *fakeStream {
	ctx, cancel := context.WithCancel(context.Background())
	return &fakeStream{ctx: ctx, cancel: cancel}
}

func (s *fakeStream) Context() context.Context { return s.ctx }

func (s *fakeStream) SendJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sendErr != nil {
		return s.sendErr
	}
	s.frames = append(s.frames, data)
	return nil
}

func (s *fakeStream) TrySend(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tryErr != nil {
		s.dropped++
		return s.tryErr
	}
	s.frames = append(s.frames, bytes.Clone(data))
	return nil
}

func (s *fakeStream) Window() application.Window { return nil }

func (s *fakeStream) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.frames)
}

func (s *fakeStream) raw(i int) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= len(s.frames) {
		return nil
	}
	return s.frames[i]
}

func (s *fakeStream) dump() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	parts := make([]string, 0, len(s.frames))
	for _, f := range s.frames {
		parts = append(parts, string(f))
	}
	return strings.Join(parts, "\n")
}

func (s *fakeStream) droppedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dropped
}

// finished — во фронтенд уже ушёл итог операции id.
func (s *fakeStream) finished(id int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.frames {
		var p frameProbe
		if json.Unmarshal(f, &p) == nil && p.Type == "sftp" && p.ID == id {
			return true
		}
	}
	return false
}

// result — единственный итог операции id.
func (s *fakeStream) result(t *testing.T, id int) fileResult {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []fileResult
	for _, f := range s.frames {
		var p frameProbe
		if json.Unmarshal(f, &p) != nil || p.Type != "sftp" || p.ID != id {
			continue
		}
		var res fileResult
		if err := json.Unmarshal(f, &res); err != nil {
			t.Fatalf("итог операции %d не разбирается: %v (%s)", id, err, f)
		}
		found = append(found, res)
	}
	if len(found) != 1 {
		t.Fatalf("итогов операции %d: %d, ожидался ровно один; кадры:\n%s", id, len(found), s.dump())
	}
	return found[0]
}

// progress — кадры хода передачи в порядке отправки.
func (s *fakeStream) progress() []progressFrame {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []progressFrame
	for _, f := range s.frames {
		var p progressFrame
		if json.Unmarshal(f, &p) == nil && p.Type == "sftpProgress" {
			out = append(out, p)
		}
	}
	return out
}

// mentionsAfterResult — есть ли после итога операции id кадр, относящийся к ней.
func (s *fakeStream) mentionsAfterResult(id int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := false
	for _, f := range s.frames {
		var p frameProbe
		if json.Unmarshal(f, &p) != nil || p.ID != id {
			continue
		}
		if seen {
			return true
		}
		seen = p.Type == "sftp"
	}
	return false
}

// gate — управляемый путь «сервер → клиент». Пока дверь открыта, ответы
// идут сразу; после hold() копятся в очереди, и клиент не получает ни
// байта — так настоящий pkg/sftp ждёт ответа. release() выпускает всё,
// drip() — ровно одну запись.
type gate struct {
	mu    sync.Mutex
	open  bool
	queue [][]byte
	wmu   sync.Mutex // сериализует запись в трубу: порядок байтов не меняется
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

// drip выпускает одну удержанную запись; дверь остаётся закрытой.
func (g *gate) drip() error {
	g.wmu.Lock()
	defer g.wmu.Unlock()
	g.mu.Lock()
	if len(g.queue) == 0 {
		g.mu.Unlock()
		return nil
	}
	b := g.queue[0]
	g.queue = g.queue[1:]
	g.mu.Unlock()
	_, err := g.dst.Write(b)
	return err
}

// serverConn — серверный конец net.Pipe: запросы клиента читаются
// напрямую; после запроса arm() дверь закрывается — сервер его обработал,
// а ответ удержан. Триггер одноразовый: fired сигнализирует тесту.
type serverConn struct {
	net.Conn
	gate     *gate
	fired    chan struct{}
	requests atomic.Int32         // прочтённые тела запросов
	holdOn   atomic.Pointer[byte] // nil — не удерживать
}

func (c *serverConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	// Заголовок пакета — 4 байта длины, тело начинается с типа; net.Pipe
	// не склеивает записи, поэтому тип всегда в начале тела.
	if n > 0 && len(p) >= 5 && p[0] != 0 {
		c.requests.Add(1)
		if typ := c.holdOn.Load(); typ != nil && p[0] == *typ {
			c.holdOn.Store(nil)
			c.gate.hold()
			select {
			case c.fired <- struct{}{}:
			default:
			}
		}
	}
	return n, err
}

func (c *serverConn) arm(typ byte) { c.holdOn.Store(&typ) }

func (c *serverConn) Write(p []byte) (int, error) { return c.gate.Write(p) }

// killableConn — клиентский конец net.Pipe с семантикой транспорта sshterm:
// после kill новые записи и чтения отказывают, а уже выполняющийся обмен
// ждёт ответа сервера.
type killableConn struct {
	net.Conn
	killed atomic.Bool
	last   atomic.Int64
}

func (c *killableConn) Read(p []byte) (int, error) {
	if c.killed.Load() {
		return 0, io.EOF
	}
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.last.Store(time.Now().UnixNano())
	}
	return n, err
}

func (c *killableConn) Write(p []byte) (int, error) {
	if c.killed.Load() {
		return 0, io.ErrClosedPipe
	}
	n, err := c.Conn.Write(p)
	if n > 0 {
		c.last.Store(time.Now().UnixNano())
	}
	return n, err
}

func (c *killableConn) Close() error {
	if c.killed.Load() {
		return io.ErrClosedPipe // как sftpPipe: stdin не трогаем, канал закрывает Kill
	}
	return c.Conn.Close()
}

// pipeChannel — sftpChannel с настоящим *sftp.Client поверх net.Pipe.
// Kill ведёт себя как при мёртвом peer: close-сообщение остаётся без
// ответа, поэтому транспорт канала держится, пока не придут данные или
// сервер не закроется (peerClose).
type pipeChannel struct {
	client *sftp.Client
	conn   *killableConn
	gate   *gate
	server *serverConn
	kills  atomic.Int32
	done   chan struct{}
}

func (c *pipeChannel) Client() *sftp.Client { return c.client }

func (c *pipeChannel) Kill() {
	c.kills.Add(1)
	c.conn.killed.Store(true)
}

func (c *pipeChannel) Dead() bool { return c.kills.Load() > 0 }

// Finished — приёмная горутина pkg/sftp вышла: транспорт клиента остановлен.
func (c *pipeChannel) Finished() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

func (c *pipeChannel) Active() time.Time {
	n := c.conn.last.Load()
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}

// peerClose — здоровый peer закрыл канал в ответ на close-сообщение.
func (c *pipeChannel) peerClose() { _ = c.server.Close() }

// rig — стенд: реальный SFTP-сервер pkg/sftp с рабочим каталогом во
// временном каталоге, своё соединение net.Pipe на каждое открытие канала.
type rig struct {
	t      *testing.T
	stream *fakeStream
	guard  *exitGuard // учёт передач «вкладки» для подтверждения закрытия окна
	root   string     // каталог сервера
	local  string     // локальный каталог: файлы для загрузки и скачивания
	upload string     // локальный файл для загрузки

	mu    sync.Mutex
	conns []net.Conn
	stop  chan struct{}
	pick  func(fileRequest) (string, error)
}

func newRig(t *testing.T) *rig {
	r := &rig{
		t:      t,
		stream: newFakeStream(),
		guard:  newExitGuard(nil, nil),
		root:   t.TempDir(),
		local:  t.TempDir(),
		stop:   make(chan struct{}),
	}
	t.Cleanup(func() {
		close(r.stop) // отпускает вспомогательные горутины тестов
		r.stream.cancel()
		r.mu.Lock()
		for _, c := range r.conns {
			c.Close()
		}
		r.mu.Unlock()
	})
	return r
}

func (r *rig) seed(name string, size int) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.root, name), testBytes(size), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) seedDir(name string) {
	r.t.Helper()
	if err := os.Mkdir(filepath.Join(r.root, name), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

// localFile готовит локальный файл для загрузки; его имя станет именем на
// сервере.
func (r *rig) localFile(name string, size int) {
	r.t.Helper()
	r.upload = filepath.Join(r.local, name)
	if err := os.WriteFile(r.upload, testBytes(size), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) remoteStat(name string) (os.FileInfo, error) {
	return os.Stat(filepath.Join(r.root, name))
}

func testBytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i * 31)
	}
	return b
}

func (r *rig) pickDefault(req fileRequest) (string, error) {
	if req.Action == "upload" {
		return r.upload, nil
	}
	return filepath.Join(r.local, req.Name), nil
}

// channel открывает канал: сервер pkg/sftp + net.Pipe + настоящий клиент.
// holdOn — тип запроса, после которого удерживается ответ (0 — никогда).
func (r *rig) channel(holdOn byte, fired chan struct{}) (*pipeChannel, error) {
	clientEnd, serverEnd := net.Pipe()
	r.mu.Lock()
	r.conns = append(r.conns, clientEnd, serverEnd)
	r.mu.Unlock()
	g := &gate{open: true, dst: serverEnd} // пишет серверным концом — читает клиент
	sc := &serverConn{Conn: serverEnd, gate: g, fired: fired}
	if holdOn != 0 {
		sc.arm(holdOn)
	}
	server, err := sftp.NewServer(sc, sftp.WithServerWorkingDirectory(r.root))
	if err != nil {
		return nil, err
	}
	go func() { _ = server.Serve() }()
	kc := &killableConn{Conn: clientEnd}
	client, err := sftp.NewClientPipe(kc, kc)
	if err != nil {
		return nil, err
	}
	ch := &pipeChannel{client: client, conn: kc, gate: g, server: sc, done: make(chan struct{})}
	go func() {
		_ = client.Wait()
		// Транспорт клиента остановлен: как закрытый SSH-канал, труба больше
		// не принимает записи сервера — удержанные ответы не должны вечно
		// ждать читателя.
		clientEnd.Close()
		close(ch.done)
	}()
	return ch, nil
}

// scriptDialer открывает каналы по сценарию; block не nil — открытие ждёт
// его закрытия, как канал, который сервер не подтверждает.
type scriptDialer struct {
	rig    *rig
	opens  atomic.Int32
	block  chan struct{}
	script func(n int) (sftpChannel, error)
}

func (d *scriptDialer) OpenSFTP() (sftpChannel, error) {
	n := int(d.opens.Add(1))
	if d.block != nil {
		select {
		case <-d.block:
		case <-d.rig.stop:
			return nil, errors.New("стенд остановлен")
		}
	}
	return d.script(n)
}

// worker — worker вкладки с короткими таймингами; передачи числятся на
// guard стенда.
func (r *rig) worker(d sftpDialer) *sftpWorker {
	pick := r.pick
	if pick == nil {
		pick = r.pickDefault
	}
	return &sftpWorker{
		stream: r.stream,
		dial:   d,
		pick: func(_ application.Window, req fileRequest) (string, error) {
			return pick(req)
		},
		guard: r.guard,
		grace: gracePeriod,
		idle:  idleLimit,
		poll:  pollPeriod,
	}
}

func (r *rig) job(req fileRequest) fileJob {
	ctx, cancel := context.WithCancel(context.Background())
	return fileJob{req: req, ctx: ctx, cancel: cancel}
}

// hungChannel возвращает канал зависшей операции с номером i.
func hungChannel(t *testing.T, w *sftpWorker, i int) *pipeChannel {
	t.Helper()
	if i >= len(w.hung) {
		t.Fatalf("зависших операций %d, ожидалась с номером %d", len(w.hung), i)
	}
	ch, ok := w.hung[i].ch.(*pipeChannel)
	if !ok {
		t.Fatalf("канал зависшей операции: %v", w.hung[i].ch)
	}
	return ch
}

func curChannel(t *testing.T, w *sftpWorker) *pipeChannel {
	t.Helper()
	ch, ok := w.cur.(*pipeChannel)
	if !ok || ch == nil {
		t.Fatalf("канал для повторного использования: %v", w.cur)
	}
	return ch
}

// Штатная работа: настоящий обмен с сервером, канал открывается один раз и
// переиспользуется, итоговые кадры — в прежнем формате.
func TestWorkerServesAndReusesChannel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("alpha.txt", 10)
		r.seedDir("beta")
		d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			return r.channel(0, nil)
		}}
		w := r.worker(d)

		for _, req := range []fileRequest{
			{ID: 1, Action: "list"},
			{ID: 2, Action: "mkdir", Name: "gamma"},
			{ID: 3, Action: "list"},
		} {
			if !w.run(r.job(req)) {
				t.Fatalf("операция %d: worker остановился; кадры:\n%s", req.ID, r.stream.dump())
			}
		}
		if n := d.opens.Load(); n != 1 {
			t.Fatalf("каналов открыто: %d, ожидался один на все операции; кадры:\n%s", n, r.stream.dump())
		}
		if got := r.stream.count(); got != 3 {
			t.Fatalf("кадров отправлено %d, ожидалось 3:\n%s", got, r.stream.dump())
		}
		// Контракт кадров: только поля type, id и (для list) listing.
		for i := range 3 {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(r.stream.raw(i), &fields); err != nil {
				t.Fatalf("кадр %d: %v", i, err)
			}
			for key := range fields {
				if key != "type" && key != "id" && key != "listing" {
					t.Fatalf("кадр %d содержит лишнее поле %q: %s", i, key, r.stream.raw(i))
				}
			}
		}
		var frame struct {
			Listing struct {
				Path    string                        `json:"path"`
				Entries []struct{ Name, Kind string } `json:"entries"`
			} `json:"listing"`
		}
		if err := json.Unmarshal(r.stream.raw(0), &frame); err != nil || frame.Listing.Path == "" {
			t.Fatalf("листинг: %v (%s)", err, r.stream.raw(0))
		}
		names := make([]string, 0, len(frame.Listing.Entries))
		for _, e := range frame.Listing.Entries {
			names = append(names, e.Name)
		}
		if strings.Join(names, " ") != "beta alpha.txt" {
			t.Fatalf("листинг: %v, ожидались «beta alpha.txt»", names)
		}
		if !strings.Contains(string(r.stream.raw(2)), "gamma") {
			t.Fatalf("после mkdir в листинге нет папки: %s", r.stream.raw(2))
		}
		if res := r.stream.result(t, 2); res.Error != "" || res.Cancelled || res.Listing != nil {
			t.Fatalf("итог mkdir: %+v", res)
		}
		ch := curChannel(t, w)
		if ch.kills.Load() != 0 || ch.Dead() {
			t.Fatalf("работающий канал остановлен: kills=%d", ch.kills.Load())
		}
	})
}

// Уже отменённое задание не открывает канал и сразу отвечает отменой.
func TestWorkerCancelledJobDoesNotDial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			return nil, errors.New("канал не нужен")
		}}
		w := r.worker(d)
		job := r.job(fileRequest{ID: 1, Action: "list"})
		job.cancel()
		if !w.run(job) {
			t.Fatalf("worker остановился; кадры:\n%s", r.stream.dump())
		}
		if d.opens.Load() != 0 {
			t.Fatalf("отменённое задание открыло канал: %d", d.opens.Load())
		}
		if res := r.stream.result(t, 1); !res.Cancelled || res.Error != "" {
			t.Fatalf("итог: %+v", res)
		}
	})
}

// Штатная отмена: сервер ожил сразу после отмены, очистка уложилась в
// льготное время. Итог — cancelled, канал переиспользуется, ничего не
// зависло, неполный локальный файл убран.
func TestWorkerCancelGracefulKeepsChannel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("data.bin", 96<<10)
		fired := make(chan struct{}, 1)
		d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			return r.channel(reqRead, fired)
		}}
		w := r.worker(d)
		if !w.run(r.job(fileRequest{ID: 1, Action: "list"})) {
			t.Fatalf("list:\n%s", r.stream.dump())
		}
		first := curChannel(t, w)

		dl := r.job(fileRequest{ID: 2, Action: "download", Name: "data.bin"})
		go func() {
			select {
			case <-fired:
			case <-r.stop:
				return
			}
			dl.cancel()
			_ = first.gate.release() // сеть ожила: ответ пришёл, очистка успевает
		}()
		start := time.Now()
		if !w.run(dl) {
			t.Fatalf("download:\n%s", r.stream.dump())
		}
		if got := time.Since(start); got >= gracePeriod {
			t.Fatalf("штатная отмена ждала %v: льготное время %v не должно было истечь", got, gracePeriod)
		}
		if res := r.stream.result(t, 2); !res.Cancelled || res.Error != "" || res.Listing != nil {
			t.Fatalf("итог штатной отмены: %+v", res)
		}
		if w.stuck() != 0 {
			t.Fatalf("штатная отмена не оставляет зависших: %d", w.stuck())
		}
		if w.cur != sftpChannel(first) || first.kills.Load() != 0 || first.Dead() {
			t.Fatalf("канал должен переиспользоваться: cur=%v kills=%d", w.cur, first.kills.Load())
		}
		if _, err := os.Stat(filepath.Join(r.local, "data.bin")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("неполный локальный файл не убран: %v", err)
		}
		// Прогресс шёл до отмены и не уходил после итога.
		if r.stream.mentionsAfterResult(2) {
			t.Fatalf("после итога ушёл кадр операции:\n%s", r.stream.dump())
		}
	})
}

// Основная регрессия: чтение зависло по-настоящему (ответы сервера
// удержаны), отмена не очистилась за льготное время. Worker возвращает
// управление, сообщает о возможном неполном файле (error без cancelled),
// останавливает только SFTP-канал, новая операция открывается на новом
// канале, а поздний ответ peer ничего не меняет и освобождает учёт.
func TestWorkerCancelStuckAbortsAndRecovers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("data.bin", 96<<10)
		fired := make(chan struct{}, 1)
		d := &scriptDialer{rig: r, script: func(n int) (sftpChannel, error) {
			if n == 1 {
				return r.channel(reqRead, fired)
			}
			return r.channel(0, nil)
		}}
		w := r.worker(d)
		dl := r.job(fileRequest{ID: 1, Action: "download", Name: "data.bin"})
		go func() {
			select {
			case <-fired:
			case <-r.stop:
				return
			}
			dl.cancel()
		}()
		start := time.Now()
		if !w.run(dl) {
			t.Fatalf("download:\n%s", r.stream.dump())
		}
		if got := time.Since(start); got < gracePeriod || got >= idleLimit {
			t.Fatalf("принудительная отмена заняла %v, ожидалось от %v до %v", got, gracePeriod, idleLimit)
		}
		if res := r.stream.result(t, 1); res.Cancelled || res.Error != errSFTPCancelStuck.Error() {
			t.Fatalf("итог принудительной отмены: %+v", res)
		}
		if len(w.hung) != 1 || w.cur != nil {
			t.Fatalf("после принудительной отмены: hung=%d cur=%v", len(w.hung), w.cur)
		}
		// Worker не ждёт брошенную горутину — и передачи уже нет в учёте
		// закрытия окна: зависший канал сам по себе не требует подтверждения.
		if n := r.guard.transfers(); n != 0 {
			t.Fatalf("после принудительной остановки передач в учёте: %d", n)
		}
		ch := hungChannel(t, w, 0)
		if ch.kills.Load() != 1 || !ch.Dead() || ch.Finished() {
			t.Fatalf("канал должен быть остановлен одним Kill и ещё держаться: kills=%d dead=%v finished=%v",
				ch.kills.Load(), ch.Dead(), ch.Finished())
		}
		sent := ch.server.requests.Load()

		// Новая операция открывается на новом канале и работает.
		if !w.run(r.job(fileRequest{ID: 2, Action: "list"})) {
			t.Fatalf("list после отмены:\n%s", r.stream.dump())
		}
		if n := d.opens.Load(); n != 2 {
			t.Fatalf("новая операция должна открыть новый канал: открытий %d", n)
		}
		if w.cur == sftpChannel(ch) {
			t.Fatal("новая операция получила остановленный канал")
		}
		if res := r.stream.result(t, 2); res.Error != "" || res.Listing == nil {
			t.Fatalf("list после отмены: %+v", res)
		}

		// Поздний ответ peer: операция завершается, ничего не отправляя
		// на сервер и во фронтенд, и освобождает учёт.
		frames := r.stream.count()
		_ = ch.gate.release()
		synctest.Wait()
		w.reap()
		if ch.server.requests.Load() != sent {
			t.Fatalf("после принудительной остановки на сервер ушли новые запросы: %d → %d",
				sent, ch.server.requests.Load())
		}
		if r.stream.count() != frames || r.stream.mentionsAfterResult(1) {
			t.Fatalf("после итога зависшей операции ушли кадры:\n%s", r.stream.dump())
		}
		if !ch.Finished() || w.stuck() != 0 {
			t.Fatalf("поздний ответ должен освободить зависшие ресурсы: finished=%v stuck=%d", ch.Finished(), w.stuck())
		}
		if _, err := os.Stat(filepath.Join(r.local, "data.bin")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("поздняя очистка не убрала неполный локальный файл: %v", err)
		}
		// Учёт освободился — новая операция снова допускается.
		if !w.run(r.job(fileRequest{ID: 3, Action: "list"})) {
			t.Fatalf("list после восстановления:\n%s", r.stream.dump())
		}
		if n := d.opens.Load(); n != 2 {
			t.Fatalf("после восстановления канал переиспользуется: открытий %d", n)
		}
	})
}

// Отмена до открытия канала не ждёт льготного времени: чистить нечего, на
// сервер ничего не отправлялось — это штатная отмена. Поздно открывшийся
// канал закрывается сразу.
func TestWorkerCancelDuringOpenIsImmediate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		block := make(chan struct{})
		var late atomic.Pointer[pipeChannel]
		d := &scriptDialer{rig: r, block: block, script: func(_ int) (sftpChannel, error) {
			ch, err := r.channel(0, nil)
			late.Store(ch)
			return ch, err
		}}
		w := r.worker(d)
		job := r.job(fileRequest{ID: 1, Action: "list"})
		go func() {
			synctest.Wait() // операция точно ждёт открытия канала
			job.cancel()
		}()
		start := time.Now()
		if !w.run(job) {
			t.Fatalf("worker остановился:\n%s", r.stream.dump())
		}
		if got := time.Since(start); got >= gracePeriod {
			t.Fatalf("отмена до открытия канала ждала %v: чистить нечего", got)
		}
		if res := r.stream.result(t, 1); !res.Cancelled || res.Error != "" {
			t.Fatalf("итог: %+v", res)
		}
		if d.opens.Load() != 1 || len(w.hung) != 1 {
			t.Fatalf("открытий %d, зависших %d", d.opens.Load(), len(w.hung))
		}

		close(block)    // сервер «вспомнил» про канал
		synctest.Wait() // канал открылся, операция его остановила и вышла
		ch := late.Load()
		if ch == nil {
			t.Fatal("канал не открылся")
		}
		if ch.kills.Load() != 1 || ch.server.requests.Load() != 1 {
			t.Fatalf("поздно открывшийся канал: kills=%d запросов=%d (ожидался только INIT)", ch.kills.Load(), ch.server.requests.Load())
		}
		// Имитатор сам не подтверждает закрытие: здоровый peer закрывает
		// канал в ответ на close-сообщение — только тогда транспорт свободен.
		ch.peerClose()
		synctest.Wait()
		w.reap()
		if !ch.Finished() || w.stuck() != 0 {
			t.Fatalf("позднее открытие не освободило учёт: finished=%v stuck=%d", ch.Finished(), w.stuck())
		}
	})
}

// Дедлайн простоя сети: отмены нет, сервер молчит дольше лимита — операция
// останавливается с объяснением, канал убит, зависшая учтена. Чтение файла
// внутри pkg/sftp не следит за контекстом, поэтому операция зависла бы
// навсегда.
func TestWorkerIdleDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("data.bin", 96<<10)
		fired := make(chan struct{}, 1)
		d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			return r.channel(reqRead, fired)
		}}
		w := r.worker(d)
		start := time.Now()
		if !w.run(r.job(fileRequest{ID: 1, Action: "download", Name: "data.bin"})) {
			t.Fatalf("download:\n%s", r.stream.dump())
		}
		if got := time.Since(start); got < idleLimit || got > idleLimit+2*pollPeriod {
			t.Fatalf("простой сети остановил операцию через %v, ожидалось около %v", got, idleLimit)
		}
		if res := r.stream.result(t, 1); res.Cancelled || res.Error != errSFTPIdle.Error() {
			t.Fatalf("итог по простою: %+v", res)
		}
		if len(w.hung) != 1 || w.cur != nil {
			t.Fatalf("после простоя: hung=%d cur=%v", len(w.hung), w.cur)
		}
		ch := hungChannel(t, w, 0)
		if ch.kills.Load() != 1 || ch.Finished() {
			t.Fatalf("канал зависшей операции должен быть остановлен и ещё держаться: kills=%d finished=%v",
				ch.kills.Load(), ch.Finished())
		}
		if n := r.guard.transfers(); n != 0 {
			t.Fatalf("после остановки по простою передача осталась в учёте: %d", n)
		}
	})
}

// Канал не открывается (сервер не подтверждает): простой сети останавливает
// операцию без предупреждения о файле — на сервер ничего не отправлялось.
func TestWorkerIdleOpenHasNoFileWarning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		d := &scriptDialer{rig: r, block: make(chan struct{}), script: func(_ int) (sftpChannel, error) {
			return nil, errors.New("не должен был открыться")
		}}
		w := r.worker(d)
		start := time.Now()
		if !w.run(r.job(fileRequest{ID: 1, Action: "list"})) {
			t.Fatalf("list:\n%s", r.stream.dump())
		}
		if got := time.Since(start); got < idleLimit {
			t.Fatalf("неоткрывшийся канал должен остановиться по простою: %v", got)
		}
		res := r.stream.result(t, 1)
		if res.Cancelled || res.Error != errSFTPIdleOpen.Error() || strings.Contains(res.Error, "неполным") {
			t.Fatalf("итог по простою открытия: %+v", res)
		}
		if len(w.hung) != 1 || w.stuck() != 1 {
			t.Fatalf("зависших %d", len(w.hung))
		}
	})
}

// Отмена во время нативного диалога — штатная: передачи не было. Канал
// останавливается сразу, горутина числится зависшей, пока пользователь не
// закроет диалог, и ничего не отправляет после него.
func TestWorkerCancelDuringDialogIsImmediate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("data.bin", 96<<10)
		dialog := make(chan struct{})
		r.pick = func(req fileRequest) (string, error) {
			<-dialog // нативный диалог открыт
			return r.pickDefault(req)
		}
		d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			return r.channel(0, nil)
		}}
		w := r.worker(d)
		dl := r.job(fileRequest{ID: 1, Action: "download", Name: "data.bin"})
		go func() {
			synctest.Wait() // операция точно в диалоге
			dl.cancel()
		}()
		start := time.Now()
		if !w.run(dl) {
			t.Fatalf("worker остановился:\n%s", r.stream.dump())
		}
		if got := time.Since(start); got >= gracePeriod {
			t.Fatalf("отмена в диалоге ждала %v: чистить нечего", got)
		}
		if res := r.stream.result(t, 1); !res.Cancelled || res.Error != "" {
			t.Fatalf("итог: %+v", res)
		}
		if len(w.hung) != 1 || w.cur != nil {
			t.Fatalf("после отмены в диалоге: hung=%d cur=%v", len(w.hung), w.cur)
		}
		ch := hungChannel(t, w, 0)
		if ch.kills.Load() != 1 {
			t.Fatalf("канал операции в диалоге должен быть остановлен: kills=%d", ch.kills.Load())
		}
		if n := r.guard.transfers(); n != 0 {
			t.Fatalf("операция, отменённая в диалоге выбора файла, числится передачей: %d", n)
		}
		if r.stream.mentionsAfterResult(1) {
			t.Fatalf("после итога ушёл кадр операции:\n%s", r.stream.dump())
		}

		close(dialog)  // пользователь закрыл диалог
		ch.peerClose() // здоровый peer ответил на закрытие канала
		synctest.Wait()
		w.reap()
		if w.stuck() != 0 || !ch.Finished() {
			t.Fatalf("закрытие диалога не освободило учёт: stuck=%d finished=%v", w.stuck(), ch.Finished())
		}
		if _, err := os.Stat(filepath.Join(r.local, "data.bin")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("после отмены в диалоге файл не должен создаваться: %v", err)
		}
		if r.stream.count() != 1 {
			t.Fatalf("лишние кадры:\n%s", r.stream.dump())
		}
	})
}

// Нативный диалог не входит в простой сети: сколько бы он ни длился, отмена
// не приходит — операция не останавливается, а после выбора файла проходит.
func TestWorkerDialogNotLimitedByIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("data.bin", 64<<10)
		dialog := make(chan struct{})
		r.pick = func(req fileRequest) (string, error) {
			<-dialog
			return r.pickDefault(req)
		}
		d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			return r.channel(0, nil)
		}}
		w := r.worker(d)
		go func() {
			synctest.Wait()
			time.Sleep(10 * idleLimit) // диалог открыт вдесятеро дольше лимита простоя
			close(dialog)
		}()
		start := time.Now()
		if !w.run(r.job(fileRequest{ID: 1, Action: "download", Name: "data.bin"})) {
			t.Fatalf("worker остановился:\n%s", r.stream.dump())
		}
		if res := r.stream.result(t, 1); res.Cancelled || res.Error != "" {
			t.Fatalf("итог: %+v", res)
		}
		if got := time.Since(start); got < 10*idleLimit {
			t.Fatalf("операция с долгим диалогом заняла %v", got)
		}
		info, err := os.Stat(filepath.Join(r.local, "data.bin"))
		if err != nil || info.Size() != 64<<10 {
			t.Fatalf("скачанный файл: %v", err)
		}
	})
}

// Активная передача не ограничена лимитом простоя: ответы сервера идут
// медленно (по одному на половину лимита), но непрерывно — операция
// длится в шесть раз дольше лимита и завершается успешно.
func TestWorkerActiveTransferNotLimitedByIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("data.bin", 320<<10)
		fired := make(chan struct{}, 1)
		d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			return r.channel(reqRead, fired)
		}}
		w := r.worker(d)
		if !w.run(r.job(fileRequest{ID: 1, Action: "list"})) {
			t.Fatalf("list:\n%s", r.stream.dump())
		}
		first := curChannel(t, w)
		go func() {
			// «Медленная, но живая сеть»: один удержанный ответ за раз.
			for range 1000 {
				synctest.Wait()
				if r.stream.finished(2) {
					return
				}
				_ = first.gate.drip()
				select {
				case <-time.After(idleLimit / 2):
				case <-r.stop:
					return
				}
			}
		}()
		start := time.Now()
		if !w.run(r.job(fileRequest{ID: 2, Action: "download", Name: "data.bin"})) {
			t.Fatalf("download:\n%s", r.stream.dump())
		}
		if got := time.Since(start); got < 5*idleLimit {
			t.Fatalf("передача должна была занять больше пяти лимитов простоя, заняла %v", got)
		}
		if res := r.stream.result(t, 2); res.Cancelled || res.Error != "" {
			t.Fatalf("итог: %+v", res)
		}
		info, err := os.Stat(filepath.Join(r.local, "data.bin"))
		if err != nil || info.Size() != 320<<10 {
			t.Fatalf("скачанный файл: %v", err)
		}
		if first.kills.Load() != 0 || w.stuck() != 0 {
			t.Fatalf("живой канал не должен был останавливаться: kills=%d stuck=%d", first.kills.Load(), w.stuck())
		}
	})
}

// Отмена и льготный дедлайн рядом: итог, пришедший до дедлайна, важнее —
// пользователь видит штатную отмену и канал переиспользуется; итог после
// дедлайна опоздал — операция остановлена принудительно, канал убит, а
// следующая открывается на новом.
func TestWorkerGraceDeadlineBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("data.bin", 64<<10)
		fired := make(chan struct{}, 1)

		// До дедлайна: сервер оживает за миг до конца льготного времени.
		d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			return r.channel(reqRead, fired)
		}}
		w := r.worker(d)
		if !w.run(r.job(fileRequest{ID: 1, Action: "list"})) {
			t.Fatalf("list:\n%s", r.stream.dump())
		}
		first := curChannel(t, w)
		for i := 2; i < 6; i++ {
			first.server.arm(reqRead)
			live := first
			dl := r.job(fileRequest{ID: i, Action: "download", Name: "data.bin"})
			go func() {
				select {
				case <-fired:
				case <-r.stop:
					return
				}
				dl.cancel()
				time.Sleep(gracePeriod - time.Millisecond)
				_ = live.gate.release()
			}()
			start := time.Now()
			if !w.run(dl) {
				t.Fatalf("download %d:\n%s", i, r.stream.dump())
			}
			if got := time.Since(start); got < gracePeriod-2*pollPeriod || got > gracePeriod+2*pollPeriod {
				t.Fatalf("операция %d завершилась через %v, ожидалось около льготного времени %v", i, got, gracePeriod)
			}
			if res := r.stream.result(t, i); !res.Cancelled || res.Error != "" {
				t.Fatalf("итог %d до дедлайна: %+v", i, res)
			}
			if first.kills.Load() != 0 || w.cur != sftpChannel(first) || w.stuck() != 0 {
				t.Fatalf("операция %d: канал должен остаться живым: kills=%d cur=%v stuck=%d",
					i, first.kills.Load(), w.cur, w.stuck())
			}
		}

		// После дедлайна: отмена не очистилась, операция остановлена.
		for i := 6; i < 9; i++ {
			stuck := first
			stuck.server.arm(reqRead) // ловушка одноразовая: предыдущая сработала
			dl := r.job(fileRequest{ID: i, Action: "download", Name: "data.bin"})
			go func() {
				select {
				case <-fired:
				case <-r.stop:
					return
				}
				// Ответ сервера остаётся удержанным: очистка не укладывается
				// в льготное время.
				dl.cancel()
			}()
			start := time.Now()
			if !w.run(dl) {
				t.Fatalf("download %d:\n%s", i, r.stream.dump())
			}
			if got := time.Since(start); got < gracePeriod || got > gracePeriod+4*pollPeriod {
				t.Fatalf("операция %d завершилась через %v, ожидалось около льготного времени %v", i, got, gracePeriod)
			}
			if res := r.stream.result(t, i); res.Cancelled || res.Error != errSFTPCancelStuck.Error() {
				t.Fatalf("итог %d после дедлайна: %+v", i, res)
			}
			if w.cur != nil || len(w.hung) != 1 {
				t.Fatalf("операция %d: канал должен быть остановлен и учтён: cur=%v hung=%d", i, w.cur, len(w.hung))
			}
			if ch := hungChannel(t, w, 0); ch != stuck || ch.kills.Load() != 1 {
				t.Fatalf("операция %d: канал остановлен не так, как ожидалось", i)
			}
			// Сервер оживает уже после принудительной остановки. synctest.Wait
			// не двигает время до таймеров, поэтому ответ освобождаем здесь
			// явно и лишь затем ждём выхода брошенной операции.
			_ = stuck.gate.release()
			synctest.Wait()
			w.reap()
			if w.stuck() != 0 {
				t.Fatalf("операция %d: учёт не освободился: %d", i, w.stuck())
			}
			// Канал убит — следующая операция открывает новый.
			if !w.run(r.job(fileRequest{ID: 100 + i, Action: "list"})) {
				t.Fatalf("list %d:\n%s", i, r.stream.dump())
			}
			if res := r.stream.result(t, 100+i); res.Error != "" || res.Listing == nil {
				t.Fatalf("list %d: %+v", i, res)
			}
			first = curChannel(t, w)
		}
	})
}

// Лимит зависших: после двух брошенных операций новый канал не открывается,
// пока peer не ответит; ответ освобождает учёт, и операции продолжаются.
func TestWorkerHungLimitAndRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("first.bin", 96<<10)
		r.seed("second.bin", 96<<10)
		fired := make(chan struct{}, 1)
		d := &scriptDialer{rig: r, script: func(n int) (sftpChannel, error) {
			if n <= 2 {
				return r.channel(reqRead, fired)
			}
			return r.channel(0, nil)
		}}
		w := r.worker(d)
		// Каждое зависшее скачивание держит свой неполный локальный файл
		// (O_EXCL): пути должны быть разными.
		for i, id := range []int{1, 2} {
			name := []string{"first.bin", "second.bin"}[i]
			if !w.run(r.job(fileRequest{ID: id, Action: "download", Name: name})) {
				t.Fatalf("download %d:\n%s", id, r.stream.dump())
			}
			if res := r.stream.result(t, id); res.Error != errSFTPIdle.Error() {
				t.Fatalf("итог %d: %+v", id, res)
			}
		}
		if w.stuck() != 2 || w.cur != nil {
			t.Fatalf("зависших %d, cur=%v", w.stuck(), w.cur)
		}
		if n := r.guard.transfers(); n != 0 {
			t.Fatalf("после остановки по простою в учёте закрытия окна остались передачи: %d", n)
		}
		// Третья операция не начинается: «один старый и текущий» уже заняты.
		if !w.run(r.job(fileRequest{ID: 3, Action: "list"})) {
			t.Fatalf("list 3:\n%s", r.stream.dump())
		}
		if res := r.stream.result(t, 3); res.Cancelled || res.Error != errSFTPHung.Error() {
			t.Fatalf("итог за пределом зависших: %+v", res)
		}
		if n := d.opens.Load(); n != 2 {
			t.Fatalf("за пределом зависших открыт новый канал: %d", n)
		}

		// Peer ответил: обе операции завершились, учёт освободился.
		for i := range 2 {
			_ = hungChannel(t, w, i).gate.release()
		}
		synctest.Wait()
		w.reap()
		if w.stuck() != 0 {
			t.Fatalf("после ответа peer зависших осталось %d", w.stuck())
		}
		if !w.run(r.job(fileRequest{ID: 4, Action: "list"})) {
			t.Fatalf("list 4:\n%s", r.stream.dump())
		}
		if res := r.stream.result(t, 4); res.Error != "" || res.Listing == nil {
			t.Fatalf("list после восстановления: %+v", res)
		}
		if n := d.opens.Load(); n != 3 {
			t.Fatalf("после восстановления должен открыться новый канал: %d", n)
		}
		for _, id := range []int{1, 2} {
			if r.stream.mentionsAfterResult(id) {
				t.Fatalf("после итога %d ушёл кадр зависшей операции:\n%s", id, r.stream.dump())
			}
		}
	})
}

// Отказ после открытия канала (сервер не дал подсистему): канал вернулся
// вместе с ошибкой — он остановлен и числится зависшим до подтверждения
// закрытия, поэтому лимит работает и для отказов: третий отказ не
// начинается, пока peer молчит, а подтверждение возвращает место.
func TestWorkerFailedOpenCountsTowardHungLimit(t *testing.T) {
	r := newRig(t)
	var stale []*stubChannel
	d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
		ch := &stubChannel{}
		ch.dead.Store(true) // OpenSFTP останавливает канал до возврата
		stale = append(stale, ch)
		return ch, errors.New("ssh: subsystem request failed")
	}}
	w := r.worker(d)
	for _, id := range []int{1, 2} {
		if !w.run(r.job(fileRequest{ID: id, Action: "list"})) {
			t.Fatalf("list %d:\n%s", id, r.stream.dump())
		}
		res := r.stream.result(t, id)
		if res.Cancelled || res.Listing != nil || !strings.Contains(res.Error, "Сервер не открыл канал SFTP") {
			t.Fatalf("итог отказа %d: %+v", id, res)
		}
	}
	if w.stuck() != 2 || w.cur != nil {
		t.Fatalf("каналы отказа должны учитываться: stuck=%d cur=%v", w.stuck(), w.cur)
	}
	// Оба места заняты неподтверждёнными каналами: новая операция не начинается.
	if !w.run(r.job(fileRequest{ID: 3, Action: "list"})) {
		t.Fatalf("list 3:\n%s", r.stream.dump())
	}
	if res := r.stream.result(t, 3); res.Cancelled || res.Error != errSFTPHung.Error() {
		t.Fatalf("итог за пределом зависших: %+v", res)
	}
	if n := d.opens.Load(); n != 2 {
		t.Fatalf("за пределом зависших открыт новый канал: %d", n)
	}

	// Peer подтвердил закрытие: учёт освободился, открытие снова пробуется.
	for _, ch := range stale {
		ch.finished.Store(true)
	}
	if !w.run(r.job(fileRequest{ID: 4, Action: "list"})) {
		t.Fatalf("list 4:\n%s", r.stream.dump())
	}
	if n := d.opens.Load(); n != 3 {
		t.Fatalf("после подтверждения закрытия должен открыться новый канал: %d", n)
	}
	if w.stuck() != 1 {
		t.Fatalf("новый отказ должен снова занять место: %d", w.stuck())
	}
}

// nilSession — сессия, чьё OpenSFTP отказало до открытия канала: как
// Session.OpenSFTP при ошибке OpenChannel, она возвращает типизированный
// nil (*sshterm.SFTPClient)(nil), а не nil интерфейса.
type nilSession struct {
	err   error
	calls atomic.Int32
}

func (s *nilSession) OpenSFTP() (*sshterm.SFTPClient, error) {
	s.calls.Add(1)
	return nil, s.err
}

// Граница адаптера sshDialer: типизированный nil раннего отказа не должен
// превращаться в «ненулевой» канал — иначе worker вызовет Dead на
// nil-указателе и упадёт. Отказ даёт ровно один итог с ошибкой, не занимает
// места в лимите и не мешает следующей операции.
func TestSSHDialerEarlyFailureIsNilChannel(t *testing.T) {
	r := newRig(t)
	sess := &nilSession{err: errors.New("ssh: handshake failed: connection lost")}
	w := r.worker(sshDialer{session: sess})
	for _, id := range []int{1, 2} {
		if !w.run(r.job(fileRequest{ID: id, Action: "list"})) {
			t.Fatalf("list %d:\n%s", id, r.stream.dump())
		}
		res := r.stream.result(t, id)
		if res.Cancelled || res.Listing != nil ||
			!strings.Contains(res.Error, "Сервер не открыл канал SFTP: ssh: handshake failed") {
			t.Fatalf("итог %d: %+v", id, res)
		}
		if w.stuck() != 0 || w.cur != nil {
			t.Fatalf("ранний отказ не должен занимать место: stuck=%d cur=%v", w.stuck(), w.cur)
		}
	}
	if n := sess.calls.Load(); n != 2 {
		t.Fatalf("после раннего отказа следующая операция не дошла до сессии: вызовов %d", n)
	}
}

// Закрытие вкладки: worker не отвечает во фронтенд, останавливает канал
// зависшей операции и выходит — всё, кроме SFTP, остаётся владельцу.
func TestWorkerTabCloseKillsChannelWithoutResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		fired := make(chan struct{}, 1)
		var opened atomic.Pointer[pipeChannel]
		// Зависает RealPath, а не Readdir: чтение каталога следит за
		// контекстом и после отмены само закрывает канал, тогда как RealPath
		// ждёт ответа — канал останавливает только worker, ровно одним Kill,
		// независимо от порядка планирования горутин.
		d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			ch, err := r.channel(reqRealpath, fired)
			opened.Store(ch)
			return ch, err
		}}
		jobs := make(chan fileJob, 1)
		exited := make(chan struct{})
		go func() {
			defer close(exited)
			runFiles(r.stream, d, jobs)
		}()
		jobs <- r.job(fileRequest{ID: 1, Action: "list"})
		go func() {
			select {
			case <-fired:
				r.stream.cancel() // вкладка закрылась, пока операция зависла
			case <-r.stop:
			}
		}()
		select {
		case <-exited:
		case <-r.stop:
			t.Fatal("runFiles не завершился после закрытия вкладки")
		}
		ch := opened.Load()
		if ch == nil || ch.kills.Load() != 1 {
			t.Fatalf("канал зависшей операции должен быть остановлен при закрытии вкладки: %v", ch)
		}
		if r.stream.count() != 0 {
			t.Fatalf("после закрытия вкладки ушли кадры:\n%s", r.stream.dump())
		}
		if d.opens.Load() != 1 {
			t.Fatalf("после закрытия вкладки открыты новые каналы: %d", d.opens.Load())
		}
	})
}

// Сломанный поток останавливает worker, и живой канал не остаётся без
// владельца.
func TestWorkerRunFilesStopsOnReportError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.stream.sendErr = errors.New("wails: stream connection closed")
		var opened atomic.Pointer[pipeChannel]
		d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			ch, err := r.channel(0, nil)
			opened.Store(ch)
			return ch, err
		}}
		jobs := make(chan fileJob, 1)
		exited := make(chan struct{})
		go func() {
			defer close(exited)
			runFiles(r.stream, d, jobs)
		}()
		jobs <- r.job(fileRequest{ID: 1, Action: "list"})
		select {
		case <-exited:
		case <-r.stop:
			t.Fatal("runFiles не завершился после ошибки отправки")
		}
		ch := opened.Load()
		if ch == nil || ch.kills.Load() != 1 {
			t.Fatalf("канал должен быть остановлен на выходе runFiles: %v", ch)
		}
	})
}

// Прогресс: кадры в прежнем формате, идут только до итога; переполненный
// транспорт теряет их молча — операция не стоит на отправке в интерфейс.
func TestWorkerProgressFrames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("data.bin", 320<<10)
		d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			return r.channel(0, nil)
		}}
		w := r.worker(d)
		if !w.run(r.job(fileRequest{ID: 1, Action: "download", Name: "data.bin"})) {
			t.Fatalf("download:\n%s", r.stream.dump())
		}
		frames := r.stream.progress()
		if len(frames) < 2 || frames[0].Done != 0 || frames[0].Total != 320<<10 ||
			frames[len(frames)-1].Done != 320<<10 || frames[0].ID != 1 || frames[0].Name != "data.bin" {
			t.Fatalf("кадры прогресса: %+v", frames)
		}
		if r.stream.mentionsAfterResult(1) {
			t.Fatalf("после итога ушёл прогресс:\n%s", r.stream.dump())
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(r.stream.raw(0), &fields); err != nil || len(fields) != 5 {
			t.Fatalf("кадр прогресса: %v (%s)", fields, r.stream.raw(0))
		}
	})
}

func TestWorkerProgressDroppedWhenTransportFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("data.bin", 64<<10)
		r.stream.tryErr = application.ErrStreamFull
		d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			return r.channel(0, nil)
		}}
		w := r.worker(d)
		if !w.run(r.job(fileRequest{ID: 1, Action: "download", Name: "data.bin"})) {
			t.Fatalf("download:\n%s", r.stream.dump())
		}
		if res := r.stream.result(t, 1); res.Cancelled || res.Error != "" {
			t.Fatalf("итог: %+v", res)
		}
		if len(r.stream.progress()) != 0 || r.stream.droppedCount() < 2 {
			t.Fatalf("прогресс при переполнении: кадров %d, отброшено %d", len(r.stream.progress()), r.stream.droppedCount())
		}
	})
}

// Запись зависла (ответы на WRITE удержаны), отмена не очистилась: итог —
// предупреждение о возможном неполном файле без автоповтора; после
// остановки на сервер не уходит ничего, даже когда peer оживает.
func TestWorkerStuckWriteSendsNothingAfterAbort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.localFile("upload.bin", 64<<10)
		fired := make(chan struct{}, 1)
		d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			return r.channel(reqWrite, fired)
		}}
		w := r.worker(d)
		up := r.job(fileRequest{ID: 1, Action: "upload"})
		go func() {
			select {
			case <-fired:
			case <-r.stop:
				return
			}
			up.cancel()
		}()
		if !w.run(up) {
			t.Fatalf("upload:\n%s", r.stream.dump())
		}
		if res := r.stream.result(t, 1); res.Cancelled || res.Error != errSFTPCancelStuck.Error() {
			t.Fatalf("итог: %+v", res)
		}
		if n := r.guard.transfers(); n != 0 {
			t.Fatalf("после принудительной остановки записи в учёте осталось %d", n)
		}
		ch := hungChannel(t, w, 0)
		if frames := r.stream.progress(); len(frames) != 1 || frames[0].Done != 0 {
			t.Fatalf("до зависшей записи должен уйти только стартовый прогресс: %+v", frames)
		}
		sent, frames := ch.server.requests.Load(), r.stream.count()

		_ = ch.gate.release() // peer оживает уже после принудительной остановки
		synctest.Wait()
		w.reap()
		if ch.server.requests.Load() != sent {
			t.Fatalf("после остановки на сервер ушли новые запросы: %d → %d", sent, ch.server.requests.Load())
		}
		if r.stream.count() != frames || r.stream.mentionsAfterResult(1) {
			t.Fatalf("после итога ушли кадры:\n%s", r.stream.dump())
		}
		// Файл на сервере не тронут поздней очисткой: ни удаления, ни новых
		// записей. Повторная запись не начиналась.
		if info, err := r.remoteStat("upload.bin"); err != nil || info.Size() > 64<<10 {
			t.Fatalf("файл на сервере: %v", err)
		}
		if w.stuck() != 0 {
			t.Fatalf("поздний ответ не освободил учёт: %d", w.stuck())
		}
	})
}

// Открытие файла и закрытие дескриптора зависают так же, как чтение и
// запись: открытие — по простою сети, закрытие после отмены — по льготному
// времени; управление возвращается, зависшая учтена.
func TestWorkerStuckOpenAndClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("data.bin", 64<<10)
		r.localFile("upload.bin", 64<<10)
		fired := make(chan struct{}, 1)

		// Открытие файла: ответ на OPEN удержан, отмены нет.
		d := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			return r.channel(reqOpen, fired)
		}}
		w := r.worker(d)
		if !w.run(r.job(fileRequest{ID: 1, Action: "upload"})) {
			t.Fatalf("upload:\n%s", r.stream.dump())
		}
		if res := r.stream.result(t, 1); res.Cancelled || res.Error != errSFTPIdle.Error() {
			t.Fatalf("итог зависшего открытия: %+v", res)
		}
		if len(w.hung) != 1 {
			t.Fatalf("зависших %d", len(w.hung))
		}
		hungChannel(t, w, 0).gate.release()
		synctest.Wait()
		w.reap()
		if w.stuck() != 0 {
			t.Fatalf("учёт после позднего открытия: %d", w.stuck())
		}

		// Закрытие дескриптора: копирование дошло до конца, ответ на CLOSE
		// удержан, пользователь отменил.
		fired2 := make(chan struct{}, 1)
		d2 := &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
			return r.channel(reqClose, fired2)
		}}
		w2 := r.worker(d2)
		dl := r.job(fileRequest{ID: 2, Action: "download", Name: "data.bin"})
		go func() {
			select {
			case <-fired2:
			case <-r.stop:
				return
			}
			dl.cancel()
		}()
		if !w2.run(dl) {
			t.Fatalf("download:\n%s", r.stream.dump())
		}
		if res := r.stream.result(t, 2); res.Cancelled || res.Error != errSFTPCancelStuck.Error() {
			t.Fatalf("итог зависшего закрытия: %+v", res)
		}
		if len(w2.hung) != 1 {
			t.Fatalf("зависших %d", len(w2.hung))
		}
	})
}

// Учёт ресурсов: канал закончившейся операции, чей транспорт ещё держится,
// остаётся в лимите зависших, пока не освободится; поздно опубликованный
// канал брошенной операции учитывается так же.
func TestWorkerReapAccountsUnfinishedChannel(t *testing.T) {
	t.Run("остановленный канал держит место до освобождения", func(t *testing.T) {
		w := &sftpWorker{stream: newFakeStream()}
		op := newStubOp(1)
		ch := &stubChannel{}
		ch.dead.Store(true)
		op.opened <- ch // канал операции известен worker до итога
		op.done <- opResult{err: context.Canceled}
		if !w.complete(op, <-op.done) {
			t.Fatal("worker остановился на здоровом потоке")
		}
		if w.stuck() != 1 || w.cur != nil {
			t.Fatalf("остановленный канал должен учитываться: stuck=%d cur=%v", w.stuck(), w.cur)
		}
		ch.finished.Store(true)
		w.reap()
		if w.stuck() != 0 {
			t.Fatalf("освободившийся канал не снят с учёта: %d", w.stuck())
		}
	})
	t.Run("поздний канал брошенной операции", func(t *testing.T) {
		w := &sftpWorker{stream: newFakeStream()}
		op := newStubOp(1)
		w.hung = append(w.hung, op)
		w.reap()
		if len(w.hung) != 1 {
			t.Fatal("работающая брошенная операция снята с учёта")
		}
		ch := &stubChannel{}
		op.opened <- ch // канал открылся позже отмены
		op.done <- opResult{err: context.Canceled}
		w.reap()
		if len(w.hung) != 0 || w.stuck() != 1 || w.retired[0] != sftpChannel(ch) {
			t.Fatalf("поздний канал должен перейти в учёт: hung=%d retired=%v", len(w.hung), w.retired)
		}
		ch.finished.Store(true)
		w.reap()
		if w.stuck() != 0 {
			t.Fatalf("освободившийся канал не снят с учёта: %d", w.stuck())
		}
	})
	t.Run("здоровая ошибка не убивает канал", func(t *testing.T) {
		w := &sftpWorker{stream: newFakeStream()}
		op := newStubOp(1)
		ch := &stubChannel{}
		op.opened <- ch
		op.done <- opResult{err: errors.New("имя уже занято")}
		if !w.complete(op, <-op.done) {
			t.Fatal("worker остановился на здоровом потоке")
		}
		if w.cur != sftpChannel(ch) || ch.kills.Load() != 0 {
			t.Fatalf("обычная ошибка не должна останавливать канал: cur=%v kills=%d", w.cur, ch.kills.Load())
		}
	})
}

// newStubOp — операция без сети для проверок учёта.
func newStubOp(id int) *sftpOp {
	ctx, cancel := context.WithCancel(context.Background())
	return &sftpOp{
		job:    fileJob{req: fileRequest{ID: id}, ctx: ctx, cancel: cancel},
		watch:  &idleWatch{},
		done:   make(chan opResult, 1),
		opened: make(chan sftpChannel, 1),
	}
}

// stubChannel — канал без сети для проверок учёта.
type stubChannel struct {
	kills    atomic.Int32
	dead     atomic.Bool
	finished atomic.Bool
}

func (c *stubChannel) Client() *sftp.Client { return nil }
func (c *stubChannel) Kill()                { c.kills.Add(1); c.dead.Store(true) }
func (c *stubChannel) Dead() bool           { return c.dead.Load() }
func (c *stubChannel) Finished() bool       { return c.finished.Load() }
func (c *stubChannel) Active() time.Time    { return time.Time{} }
