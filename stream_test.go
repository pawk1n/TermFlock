package main

// Тесты фонового writer ввода — регрессия TermFlock 0.3.7: реально
// заблокированная запись в SSH stdin не останавливает обработку ACK и SFTP,
// порядок «ввод, затем resize» сохраняется, очередь ограничена по байтам и
// кадрам, ошибки записи и переполнение сообщаются, завершение соединения
// идёт единственным путём finish и не ждёт заблокированную запись.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// waitFor ожидает условие до 2 секунд, чтобы упавший тест не зависал.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("таймаут ожидания: %s", what)
}

// waitDone ждёт выхода горутины writer.
func waitDone(t *testing.T, w *inputWriter) {
	t.Helper()
	select {
	case <-w.done:
	case <-time.After(2 * time.Second):
		t.Fatal("горутина writer не завершилась")
	}
}

// queuedFrames — размер очереди ввода (только для тестов).
func queuedFrames(w *inputWriter) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.queue)
}

// closeOrder фиксирует порядок событий завершения: финальный кадр и
// закрытия потока/сессии.
type closeOrder struct {
	mu     sync.Mutex
	events []string
}

func (o *closeOrder) record(event string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.events = append(o.events, event)
}

func (o *closeOrder) snapshot() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.events)
}

// mockTerminal — SSH-сессия для тестов. hang=true блокирует Write до
// закрытия терминала или «оживления сети», как зависший stdin SSH.
type mockTerminal struct {
	mu     sync.Mutex
	events []string

	hang      bool
	block     chan struct{}
	blockOnce sync.Once

	startOnce    sync.Once
	writeStarted chan struct{}

	closeOnce sync.Once
	closed    bool

	order      *closeOrder
	writeErr   error
	resizeErr  error
	shortWrite bool
}

func newMockTerminal(hang bool) *mockTerminal {
	m := &mockTerminal{hang: hang, writeStarted: make(chan struct{})}
	if hang {
		m.block = make(chan struct{})
	}
	return m
}

func (m *mockTerminal) Write(p []byte) (int, error) {
	m.startOnce.Do(func() { close(m.writeStarted) })
	if m.hang {
		<-m.block
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, "w:"+string(p))
	switch {
	case m.writeErr != nil:
		return 0, m.writeErr
	case m.closed:
		return 0, io.ErrClosedPipe
	case m.shortWrite && len(p) > 1:
		return len(p) - 1, nil
	default:
		return len(p), nil
	}
}

func (m *mockTerminal) Resize(cols, rows int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, fmt.Sprintf("r:%dx%d", cols, rows))
	switch {
	case m.resizeErr != nil:
		return m.resizeErr
	case m.closed:
		return io.ErrClosedPipe
	default:
		return nil
	}
}

// Close закрывает терминал и освобождает зависшие записи — как закрытие
// stdin вместе с SSH-сессией.
func (m *mockTerminal) Close() error {
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		m.mu.Unlock()
		if m.order != nil {
			m.order.record("term")
		}
		m.unblock()
	})
	return nil
}

// unblock «оживляет сеть»: зависшие записи продолжаются, терминал жив.
func (m *mockTerminal) unblock() {
	if m.hang {
		m.blockOnce.Do(func() { close(m.block) })
	}
}

// waitWriteStarted ждёт, когда writer реально войдёт в Write.
func (m *mockTerminal) waitWriteStarted(t *testing.T) {
	t.Helper()
	select {
	case <-m.writeStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("writer не начал запись")
	}
}

func (m *mockTerminal) snapshot() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.events)
}

func (m *mockTerminal) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

// mockStream — поток для тестов. Если заданы entered/gate, TrySend сигналит
// начало отправки и ждёт решения теста; sendErr имитирует переполнение
// транспорта (кадр отбрасывается).
type mockStream struct {
	mu     sync.Mutex
	sent   []string
	closed bool

	entered chan struct{}
	gate    chan struct{}
	order   *closeOrder
	sendErr error
}

func (m *mockStream) TrySend(data []byte) error {
	if m.entered != nil {
		m.entered <- struct{}{} // отправка финального кадра началась
		<-m.gate                // транспорт «занят»: ждём решения теста
	}
	if m.order != nil {
		m.order.record("send")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sendErr != nil {
		return m.sendErr
	}
	m.sent = append(m.sent, string(data))
	return nil
}

func (m *mockStream) Close() error {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	if m.order != nil {
		m.order.record("stream")
	}
	return nil
}

func (m *mockStream) messages() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.sent)
}

func (m *mockStream) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

// terminalFrame строит кадр ввода: нулевой префикс и байты терминала.
func terminalFrame(payload []byte) []byte {
	frame := make([]byte, len(payload)+1)
	copy(frame[1:], payload)
	return frame
}

// controlFrame строит управляющий кадр потока.
func controlFrame(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}

// FIFO: кадры ввода и resize пишутся строго в порядке поступления.
func TestInputWriterWritesInOrder(t *testing.T) {
	term := newMockTerminal(false)
	stream := &mockStream{}
	w := newInputWriter(term, stream)
	go w.run()

	for _, step := range []func() error{
		func() error { return w.write([]byte("a")) },
		func() error { return w.resize(100, 50) },
		func() error { return w.write([]byte("bc")) },
		func() error { return w.resize(120, 60) },
	} {
		if err := step(); err != nil {
			t.Fatalf("постановка кадра: %v", err)
		}
	}
	waitFor(t, "все четыре кадра записаны", func() bool { return len(term.snapshot()) == 4 })
	w.finish(nil)
	waitDone(t, w)

	want := []string{"w:a", "r:100x50", "w:bc", "r:120x60"}
	if got := term.snapshot(); !slices.Equal(got, want) {
		t.Fatalf("порядок нарушен: %v, ожидали %v", got, want)
	}
	if msgs := stream.messages(); len(msgs) != 0 {
		t.Fatalf("лишние финальные кадры: %v", msgs)
	}
}

// Штатное завершение при зависшей записи: finish не ждёт её, финальный
// кадр доставляется, а запись, прерванная закрытием сессии, не порождает
// ложную ошибку — арбитраж финала уже определён.
func TestFinishWhileWriteHung(t *testing.T) {
	term := newMockTerminal(true)
	stream := &mockStream{}
	w := newInputWriter(term, stream)
	go w.run()

	if err := w.write([]byte("first")); err != nil {
		t.Fatalf("первый кадр: %v", err)
	}
	term.waitWriteStarted(t)
	// Запись зависла; очередь принимает кадры дальше.
	if err := w.write([]byte("queued")); err != nil {
		t.Fatalf("кадр при зависшем writer: %v", err)
	}

	finishing := make(chan struct{})
	go func() {
		w.finish(map[string]string{"type": "ended"})
		close(finishing)
	}()
	select {
	case <-finishing:
	case <-time.After(2 * time.Second):
		t.Fatal("finish ожидает заблокированную запись")
	}

	waitDone(t, w) // закрытие сессии освободило запись — writer вышел молча
	msgs := stream.messages()
	if len(msgs) != 1 || !strings.Contains(msgs[0], `"type":"ended"`) {
		t.Fatalf("ожидали единственный финальный кадр ended: %v", msgs)
	}
	// Остаток очереди отброшен: записан только первый кадр.
	if got := term.snapshot(); !slices.Equal(got, []string{"w:first"}) {
		t.Fatalf("после завершения записаны лишние кадры: %v", got)
	}
}

// После «оживления» сети зависшая запись завершается и очередь
// дописывается в порядке поступления.
func TestInputWriterDrainsAfterRelease(t *testing.T) {
	term := newMockTerminal(true)
	w := newInputWriter(term, &mockStream{})
	go w.run()

	for _, s := range []string{"1", "2", "3"} {
		if err := w.write([]byte(s)); err != nil {
			t.Fatalf("постановка %q: %v", s, err)
		}
	}
	term.unblock()
	waitFor(t, "очередь дописана", func() bool { return len(term.snapshot()) == 3 })
	w.finish(nil)
	waitDone(t, w)
	if got := term.snapshot(); !slices.Equal(got, []string{"w:1", "w:2", "w:3"}) {
		t.Fatalf("порядок нарушен: %v", got)
	}
}

// Ошибка записи: понятное сообщение, поток и SSH-сессия закрыты,
// новые кадры отклоняются без повторного сообщения.
func TestInputWriterWriteErrorClosesConnection(t *testing.T) {
	term := newMockTerminal(false)
	term.writeErr = errors.New("канал сломан")
	stream := &mockStream{}
	w := newInputWriter(term, stream)
	go w.run()

	if err := w.write([]byte("data")); err != nil {
		t.Fatalf("постановка: %v", err)
	}
	waitFor(t, "финальный кадр отправлен", func() bool { return len(stream.messages()) == 1 })
	waitFor(t, "поток и сессия закрыты", func() bool { return stream.isClosed() && term.isClosed() })
	waitDone(t, w)

	msg := stream.messages()[0]
	if !strings.Contains(msg, `"type":"error"`) || !strings.Contains(msg, "Не удалось отправить ввод на сервер: канал сломан") {
		t.Fatalf("непонятное сообщение: %s", msg)
	}
	if err := w.write([]byte("x")); !errors.Is(err, errInputStopped) {
		t.Fatalf("ожидали errInputStopped, получили %v", err)
	}
}

// Короткая запись — тоже ошибка, ввод не теряется молча.
func TestInputWriterShortWriteClosesConnection(t *testing.T) {
	term := newMockTerminal(false)
	term.shortWrite = true
	stream := &mockStream{}
	w := newInputWriter(term, stream)
	go w.run()

	if err := w.write([]byte("data")); err != nil {
		t.Fatalf("постановка: %v", err)
	}
	waitFor(t, "финальный кадр отправлен", func() bool { return len(stream.messages()) == 1 })
	msg := stream.messages()[0]
	if !strings.Contains(msg, `"type":"error"`) || !strings.Contains(msg, "short write") {
		t.Fatalf("непонятное сообщение: %s", msg)
	}
	waitFor(t, "соединение закрыто", func() bool { return stream.isClosed() && term.isClosed() })
	waitDone(t, w)
}

// Ошибка Resize сообщает причину и закрывает соединение.
func TestInputWriterResizeErrorClosesConnection(t *testing.T) {
	term := newMockTerminal(false)
	term.resizeErr = errors.New("размер отклонён")
	stream := &mockStream{}
	w := newInputWriter(term, stream)
	go w.run()

	if err := w.resize(100, 50); err != nil {
		t.Fatalf("постановка resize: %v", err)
	}
	waitFor(t, "финальный кадр отправлен", func() bool { return len(stream.messages()) == 1 })
	msg := stream.messages()[0]
	if !strings.Contains(msg, "Не удалось изменить размер терминала: размер отклонён") {
		t.Fatalf("непонятное сообщение: %s", msg)
	}
	waitFor(t, "соединение закрыто", func() bool { return stream.isClosed() && term.isClosed() })
	waitDone(t, w)
}

// Очередь ограничена: вставка размером до 1 МиБ включительно работает,
// всё сверх — явная ошибка, а не молчаливая потеря.
func TestInputQueueLimits(t *testing.T) {
	oneMiB := make([]byte, inputQueueBytes)
	t.Run("вставка 1 МиБ", func(t *testing.T) {
		w := newInputWriter(newMockTerminal(false), &mockStream{})
		if err := w.write(oneMiB); err != nil {
			t.Fatalf("вставка %d байт должна проходить: %v", inputQueueBytes, err)
		}
	})
	t.Run("кадр больше лимита", func(t *testing.T) {
		w := newInputWriter(newMockTerminal(false), &mockStream{})
		err := w.write(make([]byte, inputQueueBytes+1))
		if !errors.Is(err, errInputTooLarge) {
			t.Fatalf("ожидали errInputTooLarge, получили %v", err)
		}
	})
	t.Run("переполнение по байтам", func(t *testing.T) {
		w := newInputWriter(newMockTerminal(false), &mockStream{})
		if err := w.write(oneMiB); err != nil {
			t.Fatalf("вставка 1 МиБ: %v", err)
		}
		if err := w.write([]byte("x")); !errors.Is(err, errInputOverflow) {
			t.Fatalf("ожидали errInputOverflow, получили %v", err)
		}
	})
	t.Run("переполнение по кадрам", func(t *testing.T) {
		w := newInputWriter(newMockTerminal(false), &mockStream{})
		for i := 0; i < inputQueueFrames; i++ {
			if err := w.write([]byte{byte(i)}); err != nil {
				t.Fatalf("кадр %d: %v", i, err)
			}
		}
		if err := w.write([]byte("x")); !errors.Is(err, errInputOverflow) {
			t.Fatalf("ожидали errInputOverflow, получили %v", err)
		}
	})
}

// Буфер кадра принадлежит writer: крупная вставка доставляется целиком,
// без искажений и обрезки.
func TestInputWriterDeliversLargeFrameIntact(t *testing.T) {
	term := newMockTerminal(false)
	w := newInputWriter(term, &mockStream{})
	go w.run()

	payload := make([]byte, inputQueueBytes)
	for i := range payload {
		payload[i] = byte(i * 7)
	}
	if err := w.write(payload); err != nil {
		t.Fatalf("вставка 1 МиБ: %v", err)
	}
	waitFor(t, "кадр записан", func() bool { return len(term.snapshot()) == 1 })
	w.finish(nil)
	waitDone(t, w)
	if got := term.snapshot(); len(got) != 1 || got[0] != "w:"+string(payload) {
		t.Fatal("кадр доставлен с искажениями")
	}
}

// Регрессия 0.3.7 (основная): запись в SSH stdin реально заблокирована, а
// цикл приёма продолжает обрабатывать ACK, SFTP (включая отмену) и resize —
// раньше всё это стояло за session.Write. Порядок «ввод, затем resize»
// сохраняется.
func TestInputLoopControlWhileWriterHung(t *testing.T) {
	term := newMockTerminal(true)
	w := newInputWriter(term, &mockStream{})
	go w.run()

	pending := make(chan struct{}, 4)
	for range 3 {
		pending <- struct{}{}
	}
	submitted := make(chan fileRequest, 2)
	loop := &inputLoop{
		pending: pending,
		input:   w,
		submit:  func(r fileRequest) { submitted <- r },
	}

	if !loop.frame(terminalFrame([]byte("paste"))) {
		t.Fatal("ввод не принят при зависшем writer")
	}
	term.waitWriteStarted(t)
	if got := term.snapshot(); len(got) != 0 {
		t.Fatalf("запись не должна была завершиться: %v", got)
	}

	// ACK: кредиты вывода сняты, пока запись заблокирована.
	if !loop.frame(controlFrame(t, map[string]any{"type": "ack", "count": 2})) {
		t.Fatal("ACK не обработан при зависшем writer")
	}
	if len(pending) != 1 {
		t.Fatalf("кредиты не сняты: осталось %d", len(pending))
	}

	// SFTP-задание и его отмена приняты немедленно, не ожидая записи.
	list := fileRequest{ID: 7, Action: "list", Dir: "/tmp"}
	cancel := fileRequest{ID: 7, Action: "cancel"}
	for _, req := range []fileRequest{list, cancel} {
		if !loop.frame(controlFrame(t, struct {
			Type    string
			Request fileRequest
		}{Type: "sftp", Request: req})) {
			t.Fatalf("SFTP %q не принят при зависшем writer", req.Action)
		}
	}
	for i, want := range []fileRequest{list, cancel} {
		select {
		case got := <-submitted:
			if got != want {
				t.Fatalf("SFTP-задание %d искажено: %+v", i, got)
			}
		default:
			t.Fatalf("SFTP-задание %d (%q) не передано", i, want.Action)
		}
	}

	// Resize принят и встанет в очередь за вводом.
	if !loop.frame(controlFrame(t, map[string]any{"type": "resize", "cols": 100, "rows": 50})) {
		t.Fatal("resize не принят при зависшем writer")
	}

	term.unblock()
	waitFor(t, "ввод и resize записаны", func() bool { return len(term.snapshot()) == 2 })
	w.finish(nil)
	waitDone(t, w)
	if got := term.snapshot(); !slices.Equal(got, []string{"w:paste", "r:100x50"}) {
		t.Fatalf("порядок «ввод, затем resize» нарушен: %v", got)
	}
}

// Переполнение при зависшем writer: понятная ошибка, корректное закрытие
// потока и сессии, без второго сообщения и без молчаливой потери.
func TestInputLoopOverflowClosesConnection(t *testing.T) {
	term := newMockTerminal(true)
	stream := &mockStream{}
	w := newInputWriter(term, stream)
	go w.run()

	loop := &inputLoop{pending: make(chan struct{}, 1), input: w, submit: func(fileRequest) {}}

	if !loop.frame(terminalFrame([]byte("a"))) {
		t.Fatal("первый кадр не принят")
	}
	term.waitWriteStarted(t) // writer определённо завис в записи
	if !loop.frame(terminalFrame(make([]byte, inputQueueBytes))) {
		t.Fatal("кадр 1 МиБ должен попадать в очередь")
	}
	if loop.frame(terminalFrame([]byte("x"))) {
		t.Fatal("переполнение должно останавливать цикл приёма")
	}
	waitFor(t, "финальный кадр и закрытия", func() bool {
		return len(stream.messages()) == 1 && stream.isClosed() && term.isClosed()
	})
	msg := stream.messages()[0]
	if !strings.Contains(msg, `"type":"error"`) || !strings.Contains(msg, "Очередь ввода переполнена") {
		t.Fatalf("непонятное сообщение: %s", msg)
	}
	// Дальнейшие кадры отклоняются молча: финал уже определён.
	if loop.frame(terminalFrame([]byte("y"))) {
		t.Fatal("после сбоя кадры должны отклоняться")
	}
	if got := stream.messages(); len(got) != 1 {
		t.Fatalf("второй финальный кадр: %v", got)
	}
	// Закрытие сессии освободило запись — writer завершился молча.
	waitDone(t, w)
	if got := term.snapshot(); !slices.Equal(got, []string{"w:a"}) {
		t.Fatalf("записаны лишние кадры: %v", got)
	}
}

// Управляемая проверка арбитража: отправка итоговой ошибки началась
// (транспорт «занят»), другая горутина пытается завершить поток до её
// окончания. Финальный кадр ровно один; кадр встаёт в очередь раньше
// закрытий; поток закрывается раньше SSH-сессии.
func TestFinishArbitrationWhileSending(t *testing.T) {
	order := &closeOrder{}
	stream := &mockStream{
		entered: make(chan struct{}),
		gate:    make(chan struct{}),
		order:   order,
	}
	term := newMockTerminal(false)
	term.order = order
	w := newInputWriter(term, stream)

	finishing := make(chan struct{})
	go func() {
		w.finish(errorEvent("Не удалось отправить ввод на сервер: разрыв"))
		close(finishing)
	}()
	<-stream.entered // отправка финального кадра началась и не закончена

	// Конкуренты (receiveInput / handleTerminal) пытаются завершить до
	// окончания отправки: они не закрывают поток и не подменяют финал.
	competed := make(chan struct{})
	go func() {
		w.finish(nil)
		w.finish(map[string]string{"type": "ended"})
		close(competed)
	}()
	if stream.isClosed() || term.isClosed() {
		t.Fatal("конкурент закрыл поток до доставки финального кадра")
	}

	close(stream.gate) // транспорт освободился
	<-finishing
	<-competed

	if got := stream.messages(); len(got) != 1 || !strings.Contains(got[0], "Не удалось отправить ввод на сервер: разрыв") {
		t.Fatalf("финальный кадр не один или подменён: %v", got)
	}
	if got := order.snapshot(); !slices.Equal(got, []string{"send", "stream", "term"}) {
		t.Fatalf("порядок завершения: %v", got)
	}
}

// Ошибка неблокирующей отправки: переполненный транспорт теряет финальный
// кадр (best effort), но закрытия выполняются, и повторный finish ничего
// не добавляет.
func TestFinishDropsFrameWhenTransportBusy(t *testing.T) {
	stream := &mockStream{sendErr: errors.New("wails: stream send buffer full")}
	term := newMockTerminal(false)
	w := newInputWriter(term, stream)

	w.finish(errorEvent("Очередь ввода переполнена: сервер не принимает данные."))

	if got := stream.messages(); len(got) != 0 {
		t.Fatalf("кадр должен быть отброшен: %v", got)
	}
	if !stream.isClosed() || !term.isClosed() {
		t.Fatal("закрытия не выполнены")
	}
	w.finish(map[string]string{"type": "ended"})
	if got := stream.messages(); len(got) != 0 {
		t.Fatalf("второй финальный кадр: %v", got)
	}
}

// ACK проверяется как раньше: ноль и больше незавершённых кадров
// закрывают соединение, валидный ACK снимает кредиты.
func TestInputLoopAckValidation(t *testing.T) {
	w := newInputWriter(newMockTerminal(false), &mockStream{})
	pending := make(chan struct{}, 4)
	for range 2 {
		pending <- struct{}{}
	}
	loop := &inputLoop{pending: pending, input: w, submit: func(fileRequest) {}}

	if loop.frame(controlFrame(t, map[string]any{"type": "ack", "count": 0})) {
		t.Fatal("ACK без кредитов должен закрывать соединение")
	}
	if loop.frame(controlFrame(t, map[string]any{"type": "ack", "count": 3})) {
		t.Fatal("ACK больше незавершённых кадров должен закрывать соединение")
	}
	if !loop.frame(controlFrame(t, map[string]any{"type": "ack", "count": 2})) {
		t.Fatal("валидный ACK отклонён")
	}
	if len(pending) != 0 {
		t.Fatalf("кредиты не сняты: %d", len(pending))
	}
}

// Ошибочные кадры закрывают соединение; пустой ввод допустим и ничего
// не ставит в очередь.
func TestInputLoopRejectsBadFrames(t *testing.T) {
	w := newInputWriter(newMockTerminal(false), &mockStream{})
	loop := &inputLoop{pending: make(chan struct{}, 1), input: w, submit: func(fileRequest) {}}

	if loop.frame(nil) {
		t.Fatal("пустой кадр должен закрывать соединение")
	}
	if loop.frame([]byte("не JSON")) {
		t.Fatal("мусорный кадр должен закрывать соединение")
	}
	if loop.frame(controlFrame(t, map[string]any{"type": "unknown"})) {
		t.Fatal("неизвестный тип должен закрывать соединение")
	}
	if !loop.frame([]byte{0}) {
		t.Fatal("пустой ввод не должен закрывать соединение")
	}
	if n := queuedFrames(w); n != 0 {
		t.Fatalf("пустой ввод не должен попадать в очередь: %d", n)
	}
}
