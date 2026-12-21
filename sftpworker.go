package main

// Принудительная остановка зависшего SFTP (исправление TermFlock 0.3.7).
//
// Раньше job.cancel отменял только контекст: OpenSFTP, Read/Write и Close
// из github.com/pkg/sftp могли ждать ответа peer вечно, и runFiles не
// освобождался — пользователь не получал результат, а следующая операция
// не начиналась. Теперь операция выполняется в отдельной горутине, а worker
// следит за отменой и простоем сети: после короткого льготного времени он
// останавливает только SFTP-канал (PTY живёт), отдаёт пользователю результат
// и не ждёт зависшую горутину.
//
// Границы библиотек, из которых исходит конструкция:
//   - pkg/sftp Client.Close ждёт выхода приёмной горутины, то есть ответа
//     peer, поэтому его никто не вызывает: остановка канала — это Kill
//     транспорта, а SSH-канал закрывается в фоне;
//   - x/crypto/ssh Channel.Close лишь отправляет close-сообщение и не
//     разблокирует локальный Read без ответа peer.
// Поэтому брошенную операцию нельзя ни дождаться, ни освободить — можно
// только учесть. Worker считает зависшими и горутины, которые ещё не вышли,
// и остановленные каналы, чей транспорт ещё держится; пока таких меньше
// двух («один старый и текущий»), новая операция открывает новый канал,
// иначе получает отказ, пока peer не ответит или вкладка не переподключится.
//
// Тот же счёт ведётся для каналов, чьё открытие отказало уже после
// открытия SSH-канала (OpenSFTP возвращает их вместе с ошибкой): без
// этого отказы на молчащем peer накапливались бы, не занимая места в лимите.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"github.com/wailsapp/wails/v3/pkg/application"
	"termflock/internal/remotefs"
	"termflock/internal/sshterm"
)

const (
	// sftpCancelGrace — время на штатную очистку после отмены: удаление
	// неполного файла и закрытие дескрипторов. Дальше SFTP-канал
	// останавливается принудительно.
	sftpCancelGrace = 5 * time.Second

	// sftpIdleTimeout — допустимый сетевой простой операции: столько в
	// SFTP-канале может не быть ни одного байта, прежде чем операция
	// считается зависшей. Это не время всей передачи: пока байты идут,
	// копирование не ограничено. Нативный диалог выбора файла тоже не
	// входит — он исключается из окна простоя.
	sftpIdleTimeout = 15 * time.Second

	// sftpIdlePoll — период проверки простоя сети и завершения брошенных
	// операций.
	sftpIdlePoll = 200 * time.Millisecond

	// maxHungSFTP — предел зависших ресурсов на вкладку. Новая операция,
	// которой нужен новый канал, начинается только пока зависших меньше:
	// таким образом одновременно остаются не больше «одного старого и
	// текущего».
	maxHungSFTP = 2
)

var (
	// errSFTPCancelStuck — отмена не уложилась в льготное время. Исход
	// записи неизвестен: это ошибка без cancelled, чтобы интерфейс не
	// показал обычную отмену вместо предупреждения.
	errSFTPCancelStuck = errors.New("отмена не завершилась вовремя: операция SFTP остановлена принудительно, передаваемый файл мог остаться неполным")
	// errSFTPIdle — сеть молчит дольше лимита простоя.
	errSFTPIdle = errors.New("сервер не отвечает: операция SFTP остановлена по простою сети, передаваемый файл мог остаться неполным")
	// errSFTPIdleOpen — сеть молчит, пока канал не открыт: на сервер ещё
	// ничего не отправлялось, предупреждение о файле не нужно.
	errSFTPIdleOpen = errors.New("сервер не отвечает: канал SFTP не открылся за отведённое время, операция остановлена, файлы не передавались")
	// errSFTPHung — зависших ресурсов слишком много, новая операция не
	// начинается.
	errSFTPHung = errors.New("слишком много зависших операций SFTP: дождитесь их завершения или переподключитесь")
)

// sftpChannel — SFTP-канал, которым владеет файловая очередь: клиент,
// принудительная остановка без PTY, признаки «остановлен» и «транспорт
// освобождён» и момент последней активности для таймаута простоя.
// *sshterm.SFTPClient реализует интерфейс; узкий seam позволяет проверять
// worker на управляемых заглушках (как sshTerminal в input.go).
type sftpChannel interface {
	Client() *sftp.Client
	Kill()
	Dead() bool
	Finished() bool
	Active() time.Time
}

// sftpDialer — часть *sshterm.Session, нужная файловой очереди: открытие
// SFTP-канала. Больше worker сессию не трогает — терминал вне игры.
//
// Если открытие отказало уже после того, как SSH-канал открыт, вместе с
// ошибкой возвращается остановленный канал: он держит горутины, пока peer
// не подтвердит закрытие, и worker учитывает его в лимите зависших до
// Finished — иначе отказы на молчащем peer накапливались бы без счёта.
type sftpDialer interface {
	OpenSFTP() (sftpChannel, error)
}

// sftpSession — часть *sshterm.Session, нужная sshDialer. Узкий интерфейс
// позволяет тесту вернуть типизированный nil, как настоящий OpenSFTP.
type sftpSession interface {
	OpenSFTP() (*sshterm.SFTPClient, error)
}

// sshDialer адаптирует *sshterm.Session к sftpDialer.
type sshDialer struct{ session sftpSession }

// OpenSFTP преобразует границу явно. Ранний отказ Session.OpenSFTP — это
// (*sshterm.SFTPClient)(nil): в интерфейсе такое значение не nil, и worker
// упал бы, вызвав Dead/Kill на nil-указателе. Поэтому nil остаётся nil, а
// ненулевой канал позднего отказа передаётся как есть — worker учтёт его.
func (d sshDialer) OpenSFTP() (sftpChannel, error) {
	ch, err := d.session.OpenSFTP()
	if ch == nil {
		return nil, err
	}
	return ch, err
}

// resultStream — часть *application.StreamConn, нужная файловой очереди:
// контекст вкладки, отправка результатов и прогресса и окно для файловых
// диалогов. SendJSON ждёт места в транспорте (итог обязан дойти), TrySend
// не ждёт (прогресс необязателен).
type resultStream interface {
	Context() context.Context
	SendJSON(v any) error
	TrySend(data []byte) error
	Window() application.Window
}

// pathPicker — нативный диалог выбора локального файла: pickTransferPath
// или заглушка в тестах.
type pathPicker func(window application.Window, r fileRequest) (string, error)

// opResult — итог операции: список для «list» и ошибка.
type opResult struct {
	listing *remotefs.Listing
	err     error
}

// sftpOp — выполняющаяся операция и её общий с worker ресурс. Горутина
// публикует открытый ею канал в opened и итог в done; оба буферизованы,
// поэтому брошенная горутина никогда не блокируется на отправке.
//
// ch пишет только горутина runFiles — после приёма из opened, так что
// чтение всегда упорядочено с публикацией; exec свой канал получает
// параметром и ch не читает.
type sftpOp struct {
	job    fileJob
	watch  *idleWatch
	gate   sync.Mutex       // сериализует отмену с отправкой прогресса и началом передачи
	done   chan opResult    // итог
	opened chan sftpChannel // канал, открытый самой операцией

	ch sftpChannel // канал операции, если он уже известен worker; nil — нет

	guard *exitGuard // учёт передачи для подтверждения закрытия окна (transfer.go)
	held  bool       // передача числится на guard; пишется под gate
}

// exec — тело горутины операции. reuse — канал worker для повторного
// использования или nil, тогда операция открывает свой.
func (op *sftpOp) exec(w *sftpWorker, reuse sftpChannel) {
	job := op.job
	// Уже отменённую операцию не начинаем: канал не открываем.
	if err := job.ctx.Err(); err != nil {
		op.done <- opResult{err: err}
		return
	}
	ch, own := reuse, false
	if ch == nil {
		opened, err := w.dial.OpenSFTP()
		if err != nil {
			// Канал мог открыться до отказа: он опубликован до итога,
			// чтобы complete учёл его как остановленный, а не потерял.
			if opened != nil {
				op.opened <- opened
			}
			op.done <- opResult{err: fmt.Errorf("Сервер не открыл канал SFTP: %w", err)}
			return
		}
		ch, own = opened, true
		// Канал опубликован до первого обращения к серверу: worker сможет
		// остановить его, где бы операция ни застряла.
		op.opened <- ch
	}
	listing, err := job.run(w.stream, ch.Client(), op, w.pick)
	if own && job.ctx.Err() != nil {
		// Собственный канал, а операцию уже отменили или бросили:
		// закрываем сами, иначе поздно открывшийся канал останется без
		// владельца. Повторное закрытие с worker безвредно: Kill
		// идемпотентен.
		ch.Kill()
	}
	op.done <- opResult{listing: listing, err: err}
}

// take забирает опубликованный горутиной канал, если он уже есть, и
// запоминает его в ch. Вызывается только из горутины runFiles.
func (op *sftpOp) take() {
	select {
	case ch := <-op.opened:
		op.ch = ch
	default:
	}
}

// result забирает готовый итог, если он уже опубликован.
func (op *sftpOp) result() (opResult, bool) {
	select {
	case res := <-op.done:
		return res, true
	default:
		return opResult{}, false
	}
}

// activeAt — время последнего байта канала операции; нулевое, пока канал
// не открыт (тогда окно простоя отсчитывается от своего начала).
func (op *sftpOp) activeAt() time.Time {
	if op.ch == nil {
		return time.Time{}
	}
	return op.ch.Active()
}

// sftpWorker — последовательный обработчик SFTP-заданий вкладки. Владеет
// каналом для повторного использования (cur), брошенными операциями (hung)
// и остановленными каналами с живым транспортом (retired). Все поля трогает
// только горутина runFiles.
type sftpWorker struct {
	stream resultStream
	dial   sftpDialer
	pick   pathPicker
	guard  *exitGuard // общий на окно учёт передач; передаётся каждой операции

	// Тайминги — поля, чтобы тесты ставили короткие значения.
	grace time.Duration // льготное время после отмены
	idle  time.Duration // лимит простоя сети; 0 — без лимита
	poll  time.Duration // период проверок

	cur     sftpChannel   // живой канал между операциями или nil
	hung    []*sftpOp     // брошенные операции, чьи горутины ещё не вышли
	retired []sftpChannel // остановленные каналы, чей транспорт ещё держится
}

// run выполняет одно задание и возвращает, может ли worker продолжать
// (false — поток сломался или вкладка закрывается, работу нужно завершить).
func (w *sftpWorker) run(job fileJob) bool {
	// Сначала убираем завершившиеся брошенные операции: их место в лимите
	// должно освободиться до проверки.
	w.reap()
	if job.ctx.Err() != nil {
		// Отменена, пока лежала в очереди: канал не открываем.
		return w.report(job, opResult{err: context.Canceled})
	}
	if w.cur == nil && w.stuck() >= maxHungSFTP {
		// Новый канал открыть нельзя, а без канала операция невозможна.
		job.cancel()
		return w.report(job, opResult{err: errSFTPHung})
	}
	op := &sftpOp{
		job:    job,
		watch:  &idleWatch{},
		done:   make(chan opResult, 1),
		opened: make(chan sftpChannel, 1),
		ch:     w.cur,   // для повторного использования; дальше канал у операции
		guard:  w.guard, // передача операции числится на общем для окна учёте
	}
	reuse := w.cur
	w.cur = nil
	op.watch.resume()
	go op.exec(w, reuse)
	return w.wait(op)
}

// stuck — число зависших ресурсов вкладки: брошенные операции (их горутины
// и каналы) плюс остановленные каналы, чей транспорт ещё держится.
func (w *sftpWorker) stuck() int { return len(w.hung) + len(w.retired) }

// wait следит за выполняющейся операцией: результат, отмена с льготным
// временем, простой сети, поздние завершения брошенных и останов вкладки.
func (w *sftpWorker) wait(op *sftpOp) bool {
	tick := time.NewTicker(w.poll)
	defer tick.Stop()

	var (
		ctxJob = op.job.ctx.Done()
		grace  <-chan time.Time
	)
	for {
		select {
		case res := <-op.done:
			return w.complete(op, res)
		case ch := <-op.opened:
			op.ch = ch
		case <-ctxJob:
			// Отмена принята: дальше ждём только штатной очистки.
			ctxJob = nil
			if res, ok := op.result(); ok {
				return w.complete(op, res) // операция завершилась вместе с отменой
			}
			w.cancel(op)
			op.take()
			if op.ch == nil || op.watch.paused() {
				// Нечего чистить: канал ещё не открыт (на сервер ничего не
				// отправлялось) или операция стоит в нативном диалоге
				// выбора файла (передача не начиналась). Это штатная
				// отмена, а горутина числится зависшей, пока OpenSFTP не
				// вернётся или пользователь не закроет диалог.
				return w.abort(op, opResult{err: context.Canceled})
			}
			grace = time.After(w.grace)
		case <-grace:
			// Штатная очистка не успела. Итог мог прийти вместе с дедлайном —
			// он важнее: операция завершилась сама.
			if res, ok := op.result(); ok {
				return w.complete(op, res)
			}
			return w.abort(op, opResult{err: op.cancelError()})
		case <-tick.C:
			op.take() // канал мог открыться одновременно с тиком
			w.reap()
			if w.idle > 0 && op.watch.stalled(time.Now(), op.activeAt(), w.idle) {
				if res, ok := op.result(); ok {
					return w.complete(op, res)
				}
				return w.abort(op, opResult{err: op.idleError()})
			}
		case <-w.stream.Context().Done():
			// Остановка вкладки: результат уже никому не нужен, SSH-сеанс
			// закроет handleTerminal — оно же освободит брошенные горутины.
			w.settle(op)
			w.abandon(op)
			return false
		}
	}
}

// cancelError объясняет принудительную остановку после отмены: если операция
// всё ещё в нативном диалоге (отмена могла прийти за мгновение до его
// открытия), передачи не было и это штатная отмена; иначе исход записи
// неизвестен.
func (op *sftpOp) cancelError() error {
	if op.watch.paused() {
		return context.Canceled
	}
	return errSFTPCancelStuck
}

// idleError объясняет остановку по простою сети: пока канал не открыт, на
// сервер ничего не отправлялось и предупреждение о файле не нужно.
func (op *sftpOp) idleError() error {
	if op.ch == nil {
		return errSFTPIdleOpen
	}
	return errSFTPIdle
}

// cancel отменяет контекст операции под guard: пока guard занят, прогресс не
// отправляется, после — контекст уже отменён и прогресс невозможен. Итог
// отправляется после cancel, поэтому кадр прогресса никогда не оказывается
// позади итогового. Сама по себе отмена передачу с учёта закрытия окна не
// снимает — это делает settle.
func (w *sftpWorker) cancel(op *sftpOp) {
	op.gate.Lock()
	op.job.cancel()
	op.gate.Unlock()
}

// settle завершает операцию со стороны worker — итог получен, операция
// остановлена принудительно или вкладка закрыта — и тем же шагом под gate
// отменяет её и снимает передачу с учёта закрытия окна (guard.go). После
// отмены горутина операции либо уже вышла, либо уже не имеет права начать
// передачу (beginTransfer видит отмену под тем же gate): поздний выход
// счётчик не меняет, брошенную горутину ждать не нужно. Штатная отмена идёт
// без settle — пока длится её льготная очистка, передача остаётся живой.
func (w *sftpWorker) settle(op *sftpOp) {
	op.gate.Lock()
	op.job.cancel()
	op.release()
	op.gate.Unlock()
}

// complete оформляет штатный итог и решает судьбу канала.
func (w *sftpWorker) complete(op *sftpOp, res opResult) bool {
	w.settle(op)
	op.take() // канал мог прийти одновременно с итогом
	if op.ch != nil && (op.ch.Dead() || (res.err != nil && lostConnection(res.err))) {
		// Канал не переиспользуется: он уже остановлен (операцию отменили,
		// а успела она или нет — транспорт мёртв) либо соединение потеряно.
		// Запись не повторяется автоматически.
		op.ch.Kill()
		w.retire(op.ch)
	} else {
		w.cur = op.ch
	}
	return w.report(op.job, res)
}

// abort останавливает зависшую операцию: отменяет контекст (запрещая
// дальнейшие изменения и поздний прогресс), принудительно закрывает только
// её SFTP-канал и оставляет горутину до фактического завершения — она
// числится зависшей и учитывается в лимите. Поздний итог не отправляется:
// пользователь уже получил результат.
func (w *sftpWorker) abort(op *sftpOp, res opResult) bool {
	w.settle(op)
	w.abandon(op)
	w.hung = append(w.hung, op)
	return w.report(op.job, res)
}

// abandon останавливает канал операции, не дожидаясь горутины: после
// отмены она не может отправить на сервер ничего нового.
func (w *sftpWorker) abandon(op *sftpOp) {
	op.take()
	if op.ch != nil {
		op.ch.Kill()
	}
}

// halt останавливает канал, оставшийся между операциями, — при закрытии
// вкладки и на выходе runFiles.
func (w *sftpWorker) halt() {
	if w.cur != nil {
		w.cur.Kill()
		w.cur = nil
	}
}

// retire учитывает остановленный канал, пока его транспорт не освободился.
func (w *sftpWorker) retire(ch sftpChannel) {
	if !ch.Finished() {
		w.retired = append(w.retired, ch)
	}
}

// reap убирает из учёта завершившиеся брошенные операции (поздний ответ
// peer или разрыв) — их итог отбрасывается — и остановленные каналы, чей
// транспорт вышел. Канал закончившейся операции ещё может держать транспорт:
// он переходит в retired.
func (w *sftpWorker) reap() {
	kept := w.hung[:0]
	for _, op := range w.hung {
		select {
		case <-op.done:
			op.take()
			if op.ch != nil {
				w.retire(op.ch)
			}
		default:
			kept = append(kept, op)
		}
	}
	clear(w.hung[len(kept):]) // не удерживать ссылки в простаивающих слотах
	w.hung = kept

	live := w.retired[:0]
	for _, ch := range w.retired {
		if !ch.Finished() {
			live = append(live, ch)
		}
	}
	clear(w.retired[len(live):])
	w.retired = live
}

// lostConnection — ошибка означает обрыв SFTP-соединения: канал мёртв.
func lostConnection(err error) bool {
	return errors.Is(err, sftp.ErrSSHFxConnectionLost) ||
		errors.Is(err, sftp.ErrSSHFxNoConnection)
}

// report отправляет результат во фронтенд в прежнем формате и возвращает,
// может ли worker продолжать: ошибка отправки означает сломанный поток.
// Отмена и ошибка идут существующими полями cancelled и error — UI не
// меняется.
func (w *sftpWorker) report(job fileJob, res opResult) bool {
	result := fileResult{Type: "sftp", ID: job.req.ID, Listing: res.listing}
	switch {
	case errors.Is(res.err, context.Canceled):
		result.Cancelled = true
	case res.err != nil:
		result.Error = res.err.Error()
	}
	if err := w.stream.SendJSON(result); err != nil {
		if !errors.Is(err, application.ErrStreamTooLarge) {
			return false
		}
		_ = w.stream.SendJSON(fileResult{Type: "sftp", ID: job.req.ID, Error: "Слишком большой список файлов."})
	}
	return true
}

// idleWatch — окно сетевой активности одной операции. pause прячет окно
// (нативный диалог выбора файла не входит в таймаут простоя), resume
// открывает заново с текущего момента; stalled спрашивает, не молчит ли
// сеть дольше лимита.
type idleWatch struct {
	mu       sync.Mutex
	armed    bool
	baseline time.Time
}

func (w *idleWatch) pause() {
	w.mu.Lock()
	w.armed = false
	w.mu.Unlock()
}

func (w *idleWatch) resume() {
	w.mu.Lock()
	w.armed = true
	w.baseline = time.Now()
	w.mu.Unlock()
}

func (w *idleWatch) paused() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.armed
}

// stalled — окно открыто и с последнего байта канала (или с начала окна)
// прошло больше limit.
func (w *idleWatch) stalled(now, lastActive time.Time, limit time.Duration) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.armed {
		return false
	}
	last := w.baseline
	if lastActive.After(last) {
		last = lastActive
	}
	return now.Sub(last) > limit
}
