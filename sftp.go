package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/pkg/sftp"
	"github.com/wailsapp/wails/v3/pkg/application"
	"termflock/internal/remotefs"
	"termflock/internal/sshterm"
)

// Only remote names cross the stream. Local paths come exclusively from
// native pickers and file contents never pass through the WebView.
type fileRequest struct {
	ID                         int
	Action, Dir, Name, NewName string
}

type fileJob struct {
	req    fileRequest
	ctx    context.Context
	cancel context.CancelFunc
}

// Owned by receiveInput. Never block terminal input, resize or ACKs on a
// network round trip or a file picker. The panel submits one job at a time.
type fileQueue struct {
	jobs    chan fileJob
	current fileJob
}

func (q *fileQueue) submit(c *application.StreamConn, session *sshterm.Session, r fileRequest) {
	if r.Action == "cancel" {
		if q.current.cancel != nil && q.current.req.ID == r.ID {
			q.current.cancel()
		}
		return
	}
	if q.jobs == nil {
		// One slot bridges the gap between sending a result and the next receive.
		q.jobs = make(chan fileJob, 1)
		// Операции уходят в sftpWorker (sftpworker.go): он останавливает
		// зависший SFTP, не трогая PTY, и всегда отвечает вкладке результатом.
		go runFiles(c, sshDialer{session: session}, q.jobs)
	}
	ctx, cancel := context.WithCancel(c.Context())
	job := fileJob{req: r, ctx: ctx, cancel: cancel}
	select {
	case q.jobs <- job:
		q.current = job
	default:
		cancel()
		_ = c.SendJSON(fileResult{Type: "sftp", ID: r.ID, Error: "Дождитесь завершения предыдущей операции."})
	}
}

type fileResult struct {
	Type      string            `json:"type"`
	ID        int               `json:"id"`
	Error     string            `json:"error,omitempty"`
	Cancelled bool              `json:"cancelled,omitempty"`
	Listing   *remotefs.Listing `json:"listing,omitempty"`
}

// runFiles обрабатывает задания вкладки до остановки потока. Зависший SFTP
// останавливает sftpWorker — не PTY. Ошибка отправки результата означает
// сломанный поток: работа завершается, и живой канал не остаётся без
// владельца.
func runFiles(c resultStream, dial sftpDialer, jobs <-chan fileJob) {
	w := newSftpWorker(c, dial, appGuard)
	defer w.halt()
	for {
		select {
		case <-c.Context().Done():
			return
		case job, ok := <-jobs:
			if !ok || !w.run(job) {
				return
			}
		}
	}
}

// newSftpWorker — worker вкладки с рабочими таймингами и нативным диалогом
// выбора файла. guard — общий на окно учёт передач для подтверждения
// закрытия (guard.go); тесты подменяют тайминги и диалог полями.
func newSftpWorker(c resultStream, dial sftpDialer, guard *exitGuard) *sftpWorker {
	return &sftpWorker{
		stream: c,
		dial:   dial,
		pick:   pickTransferPath,
		guard:  guard,
		grace:  sftpCancelGrace,
		idle:   sftpIdleTimeout,
		poll:   sftpIdlePoll,
	}
}

// run выполняет файловую операцию на клиенте канала; op — состояние
// операции, общее с worker (окно простоя сети и запрет прогресса после
// отмены), pick — нативный диалог выбора локального файла.
func (job fileJob) run(c resultStream, client *sftp.Client, op *sftpOp, pick pathPicker) (*remotefs.Listing, error) {
	r, ctx := job.req, job.ctx
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch r.Action {
	case "list":
		list, err := remotefs.List(ctx, client, r.Dir)
		if err != nil {
			return nil, err
		}
		return &list, nil
	case "mkdir":
		return nil, remotefs.Mkdir(client, r.Dir, r.Name)
	case "rename":
		return nil, remotefs.Rename(
			client,
			r.Dir,
			r.Name,
			r.NewName,
		)
	case "remove":
		return nil, remotefs.Remove(client, r.Dir, r.Name)
	case "upload", "download":
		return nil, job.transfer(c, client, op, pick)
	default:
		return nil, errors.New("Неизвестная операция SFTP.")
	}
}

func (job fileJob) transfer(c resultStream, client *sftp.Client, op *sftpOp, pick pathPicker) error {
	r, ctx := job.req, job.ctx
	if err := ctx.Err(); err != nil {
		// Отмена пришла до диалога: не открываем его после отмены.
		return err
	}
	// Нативный диалог может длиться сколько угодно: он не входит в
	// таймаут простоя сети.
	op.watch.pause()
	local, err := pick(c.Window(), r)
	op.watch.resume()
	if err != nil {
		return fmt.Errorf("Ошибка выбора файла: %w", err)
	}
	if local == "" || ctx.Err() != nil {
		return context.Canceled
	}
	// С этого момента и до завершения операции (sftpWorker.settle) передача
	// защищена от закрытия окна (guard.go); отказ означает, что окно уже
	// закрывается.
	if err := op.beginTransfer(); err != nil {
		return err
	}
	progress := &transferProgress{stream: c, op: op, id: r.ID, name: filepath.Base(local)}
	if r.Action == "upload" {
		return remotefs.Upload(
			ctx,
			client,
			r.Dir,
			local,
			progress.report,
		)
	}
	return remotefs.Download(
		ctx,
		client,
		r.Dir,
		r.Name,
		local,
		progress.report,
	)
}

// progressEvery — минимальный интервал кадров sftpProgress.
const progressEvery = 120 * time.Millisecond

// progressFrame — ход передачи на фронтенде (не итог): необязательные кадры,
// итог подтверждает только кадр sftp.
type progressFrame struct {
	Type  string `json:"type"`
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
}

// transferProgress шлёт ход передачи: не чаще раза в progressEvery и
// никогда после отмены — к этому моменту итоговый результат уже мог уйти
// пользователю, поздний прогресс его только запутал бы. Проверка отмены и
// отправка держат guard операции, поэтому кадр не может встать позади
// итога. Отправка неблокирующая: переполненный транспорт просто теряет
// кадр прогресса, операция не стоит на отправке в интерфейс.
type transferProgress struct {
	stream resultStream
	op     *sftpOp
	id     int
	name   string

	last time.Time
}

func (p *transferProgress) report(done, total int64) {
	p.op.gate.Lock()
	defer p.op.gate.Unlock()
	if p.op.job.ctx.Err() != nil {
		return
	}
	if !p.last.IsZero() && time.Since(p.last) < progressEvery && done != total {
		return
	}
	p.last = time.Now()
	data, err := json.Marshal(progressFrame{
		Type: "sftpProgress", ID: p.id, Name: p.name, Done: done, Total: total,
	})
	if err != nil {
		return
	}
	_ = p.stream.TrySend(data)
}

func pickTransferPath(window application.Window, r fileRequest) (string, error) {
	if window == nil {
		return "", context.Canceled
	}
	dialog := application.Get().Dialog
	if r.Action == "upload" {
		return dialog.OpenFile().AttachToWindow(window).CanChooseFiles(true).
			SetTitle("Загрузить файл на сервер").PromptForSingleSelection()
	}
	return dialog.SaveFile().AttachToWindow(window).SetFilename(suggestedFilename(r.Name)).
		SetMessage("Скачать файл под новым именем").PromptForSingleSelection()
}

// A remote name must never preselect a share, drive, device or alternate stream.
func suggestedFilename(name string) string {
	if name == "." || name == ".." || !filepath.IsLocal(name) {
		return "download"
	}
	if strings.ContainsAny(name, `/\:*?"<>|`) || strings.TrimRight(name, ". ") != name {
		return "download"
	}
	// Some Windows versions treat NUL.txt and similar names differently
	// depending on the API. Check the stem independently of the extension.
	stem, _, _ := strings.Cut(name, ".")
	if stem != "" && !filepath.IsLocal(strings.TrimRight(stem, " ")) {
		return "download"
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return "download"
		}
	}
	return name
}
