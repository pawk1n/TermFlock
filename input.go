package main

// Фоновый writer ввода (исправление TermFlock 0.3.7). Раньше session.Write
// выполнялся прямо в цикле приёма: при переполнении окна удалённого канала
// запись зависала и останавливала обработку ACK, отмену SFTP и resize, а
// заполненный вывод мог заблокировать ввод навсегда. Теперь ввод и resize
// пишет одна фоновая горутина через упорядоченную ограниченную очередь, а
// цикл приёма обрабатывает управляющие сообщения, не ожидая сети.
// Завершение соединения после ready идёт единственным путём — finish.

import (
	"encoding/json"
	"errors"
	"io"
	"sync"
)

// Лимиты очереди ввода. Кадр размером до 1 МиБ включительно помещается в
// пустую очередь — столько фронтенд разрешает одной вставкой; мелкие кадры
// ограничиваются по количеству.
const (
	inputQueueBytes  = 1 << 20 // байты ожидающего отправку ввода
	inputQueueFrames = 4096    // кадры: защита от очереди мелких записей
)

var (
	// errInputStopped — ввод остановлен: соединение закрывается, финальный
	// кадр уже определён. Пользователю не сообщается.
	errInputStopped = errors.New("ввод остановлен")
	// errInputOverflow — очередь заполнена, кадр не помещается.
	errInputOverflow = errors.New("очередь ввода переполнена")
	// errInputTooLarge — кадр больше байтового лимита очереди.
	errInputTooLarge = errors.New("кадр ввода превышает лимит очереди")
)

// sshTerminal — часть *sshterm.Session, нужная фоновому вводу. Узкий
// интерфейс позволяет проверять writer на управляемых заглушках.
type sshTerminal interface {
	Write(p []byte) (int, error)
	Resize(cols, rows int) error
	Close() error
}

// finishStream — поток для единственного финального кадра и закрытия
// соединения; *application.StreamConn удовлетворяет интерфейсу. TrySend
// неблокирующий: переполненный или закрытый транспорт теряет кадр.
type finishStream interface {
	TrySend(data []byte) error
	Close() error
}

// inputFrame — единица работы writer: байты терминала или размер PTY.
type inputFrame struct {
	data       []byte
	resize     bool
	cols, rows int
}

// inputWriter — упорядоченная ограниченная очередь ввода, её горутина и
// единый путь завершения соединения. Владелец — handleTerminal. Заблокированную
// запись ожидать нельзя — её освобождает только закрытие транспорта, поэтому
// finish закрывает поток (отмена его контекста рвёт TCP, а с ним и сессию)
// раньше закрытия SSH-сессии.
type inputWriter struct {
	term   sshTerminal
	report finishStream

	once     sync.Once // арбитраж финального кадра и закрытий: один победитель
	mu       sync.Mutex
	cond     *sync.Cond
	queue    []inputFrame
	bytes    int
	stopping bool // приём и отправка ввода прекращены

	done chan struct{} // закрывается при выходе run
}

func newInputWriter(term sshTerminal, report finishStream) *inputWriter {
	w := &inputWriter{term: term, report: report, done: make(chan struct{})}
	w.cond = sync.NewCond(&w.mu)
	return w
}

// run — тело фоновой горутины; запускает владелец. Пишет кадры по одному
// в порядке поступления. Ошибка записи (включая короткую запись)
// завершает соединение через finish; при остановке остаток очереди
// отбрасывается — сессия уже завершается.
func (w *inputWriter) run() {
	defer close(w.done)
	for {
		f, ok := w.next()
		if !ok {
			return
		}
		var err error
		if f.resize {
			err = w.term.Resize(f.cols, f.rows)
		} else {
			var n int
			n, err = w.term.Write(f.data)
			if err == nil && n != len(f.data) {
				err = io.ErrShortWrite
			}
		}
		if err == nil {
			continue
		}
		if f.resize {
			w.finish(errorEvent("Не удалось изменить размер терминала: " + err.Error()))
		} else {
			w.finish(errorEvent("Не удалось отправить ввод на сервер: " + err.Error()))
		}
		return
	}
}

// next забирает первый кадр; false — работа закончена: очередь пуста или
// ввод остановлен (остаток отбрасывается).
func (w *inputWriter) next() (inputFrame, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for len(w.queue) == 0 && !w.stopping {
		w.cond.Wait()
	}
	if w.stopping {
		return inputFrame{}, false
	}
	f := w.queue[0]
	w.queue[0] = inputFrame{} // пустой слот не удерживает буфер кадра
	w.queue = w.queue[1:]
	w.bytes -= len(f.data)
	return f, true
}

// write ставит байты терминала. Никогда не блокируется; владение p
// переходит очереди — после вызова буфер изменять нельзя.
func (w *inputWriter) write(p []byte) error {
	return w.enqueue(inputFrame{data: p})
}

// resize ставит смену размера PTY в ту же очередь: порядок
// «ввод, затем resize» сохраняется.
func (w *inputWriter) resize(cols, rows int) error {
	return w.enqueue(inputFrame{resize: true, cols: cols, rows: rows})
}

// enqueue добавляет кадр без блокировки. Очередь ограничена байтами и
// числом кадров: кадр сверх лимита или не помещающийся остаток — ошибка,
// ввод молча не теряется.
func (w *inputWriter) enqueue(f inputFrame) error {
	n := len(f.data)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopping {
		return errInputStopped
	}
	if n > inputQueueBytes {
		return errInputTooLarge
	}
	if w.bytes+n > inputQueueBytes || len(w.queue) >= inputQueueFrames {
		return errInputOverflow
	}
	w.queue = append(w.queue, f)
	w.bytes += n
	w.cond.Signal()
	return nil
}

// stop прекращает приём и отправку ввода; вызывается только из finish.
func (w *inputWriter) stop() {
	w.mu.Lock()
	w.stopping = true
	w.mu.Unlock()
	w.cond.Broadcast()
}

// finish — единственный путь завершения соединения после ready. Первый
// вызвавший (receiveInput, writer или handleTerminal) побеждает; остальные
// вызовы ждут его и ничего не делают. Победитель останавливает приём и
// очередь, отправляет финальный кадр (v == nil — без кадра; TrySend —
// best effort, без ожидания места в транспорте) и закрывает соединение:
// сначала поток (отмена контекста рвёт TCP и освобождает зависшие записи),
// затем SSH-сессию. Замки очереди при I/O не держатся.
func (w *inputWriter) finish(v any) {
	w.once.Do(func() {
		w.stop()
		if v != nil {
			if data, err := json.Marshal(v); err == nil {
				_ = w.report.TrySend(data)
			}
		}
		_ = w.report.Close()
		_ = w.term.Close()
	})
}

// errorEvent — финальный кадр с сообщением об ошибке ввода.
func errorEvent(msg string) any {
	return map[string]string{"type": "error", "message": msg}
}

// inputLoop разбирает кадры, принятые из потока. Байты терминала и resize
// уходят в очередь inputWriter; ACK и SFTP обрабатываются сразу, не
// ожидая ни записей в SSH, ни очереди.
type inputLoop struct {
	pending <-chan struct{} // кредиты вывода; ACK возвращает их
	input   *inputWriter
	submit  func(fileRequest) // постановка SFTP-задания: fileQueue.submit
}

// frame обрабатывает один кадр. false — соединение нужно закрыть: кадр
// ошибочен либо очередь ввода переполнена.
func (l *inputLoop) frame(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	if b[0] == 0 {
		if len(b) == 1 {
			return true // пустой ввод — нечего отправлять
		}
		// Кадр принадлежит только этому вызову; после постановки
		// receiveInput его больше не использует.
		if err := l.input.write(b[1:]); err != nil {
			return l.enqueueFailed(err)
		}
		return true
	}
	var msg struct {
		Type              string
		Cols, Rows, Count int
		Request           fileRequest
	}
	if json.Unmarshal(b, &msg) != nil {
		return false
	}
	switch msg.Type {
	case "sftp":
		l.submit(msg.Request)
		return true
	case "ack":
		// Кредиты снимает только этот цикл, поэтому ACK не может
		// превысить число незавершённых кадров вывода.
		if msg.Count < 1 || msg.Count > len(l.pending) {
			return false
		}
		for range msg.Count {
			<-l.pending
		}
		return true
	case "resize":
		if err := l.input.resize(msg.Cols, msg.Rows); err != nil {
			return l.enqueueFailed(err)
		}
		return true
	default:
		return false
	}
}

// enqueueFailed обрабатывает отказ постановки: переполнение завершает
// соединение с сообщением, остановка — молча (финал уже определён).
func (l *inputLoop) enqueueFailed(err error) bool {
	if !errors.Is(err, errInputStopped) {
		l.input.finish(errorEvent(inputFailMessage(err)))
	}
	return false
}

// inputFailMessage переводит ошибку очереди в текст для пользователя.
func inputFailMessage(err error) string {
	switch {
	case errors.Is(err, errInputTooLarge):
		return "Фрагмент ввода превышает 1 МиБ."
	case errors.Is(err, errInputOverflow):
		return "Очередь ввода переполнена: сервер не принимает данные."
	default:
		return "Не удалось передать ввод: " + err.Error()
	}
}
