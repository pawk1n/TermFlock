package main

// Тесты учёта передач для подтверждения закрытия окна (guard.go,
// transfer.go). Worker'ы всех вкладок считают живые передачи на общем
// exitGuard, а хук WindowClosing закрывает окно без диалога, только когда
// счётчик пуст. Стенд тот же, что в sftpworker_test.go: настоящий pkg/sftp
// над net.Pipe, «зависание» — удержанный ответ сервера; время движется
// только в пузыре testing/synctest.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// dialerHolding — dialer, чьи каналы удерживают ответ на запрос hold;
// последний открытый канал доступен через opened (см. rig.channel).
func dialerHolding(r *rig, hold byte, fired chan struct{}, opened *atomic.Pointer[pipeChannel]) *scriptDialer {
	return &scriptDialer{rig: r, script: func(_ int) (sftpChannel, error) {
		ch, err := r.channel(hold, fired)
		if err == nil {
			opened.Store(ch)
		}
		return ch, err
	}}
}

// startOp выполняет операцию worker'ом в своей горутине; канал возвращает,
// может ли worker продолжать.
func startOp(w *sftpWorker, job fileJob) <-chan bool {
	done := make(chan bool, 1)
	go func() { done <- w.run(job) }()
	return done
}

// Протокол под gate без сети: начало штатной отмены передачу не снимает
// (идёт льготная очистка); операцию снимает с учёта worker — ровно один
// раз, повторный вызов ничего не делает; отменённая до начала передача не
// регистрируется.
func TestTransferRegistrationUnderGate(t *testing.T) {
	g := newExitGuard(nil, nil)
	w := &sftpWorker{stream: newFakeStream(), guard: g}

	op := newStubOp(1)
	op.guard = g
	if err := op.beginTransfer(); err != nil {
		t.Fatalf("начало передачи: %v", err)
	}
	if n := g.transfers(); n != 1 {
		t.Fatalf("после начала в учёте %d, ожидалась одна", n)
	}
	w.cancel(op) // начало штатной отмены: контекст отменён, очистка ещё идёт
	if n := g.transfers(); n != 1 {
		t.Fatalf("после начала штатной отмены в учёте %d, ожидалась одна", n)
	}
	w.settle(op) // worker завершил операцию: отмена и снятие — один шаг под gate
	if n := g.transfers(); n != 0 {
		t.Fatalf("после завершения worker'ом в учёте %d", n)
	}
	op.release() // поздний выход горутины операции: снимать уже нечего
	op.release()
	if n := g.transfers(); n != 0 {
		t.Fatalf("поздний выход изменил счётчик: %d", n)
	}

	late := newStubOp(2)
	late.guard = g
	w.settle(late) // отменено и брошено, пока был открыт диалог выбора файла
	if err := late.beginTransfer(); !errors.Is(err, context.Canceled) {
		t.Fatalf("передача после отмены начата: %v", err)
	}
	if n := g.transfers(); n != 0 {
		t.Fatalf("отменённая передача числится: %d", n)
	}

	refused := newStubOp(3)
	refused.guard = g
	g.decided(true) // решено закрыть окно
	if err := refused.beginTransfer(); err != errExitClosing {
		t.Fatalf("передача после решения закрыться: %v, ожидался отказ", err)
	}
}

// Передача числится, пока идёт, в обе стороны: с обращения к remotefs
// (удержанный запрос — операция уже внутри передачи) и до итога;
// завершённая передача снимается с учёта.
func TestTransferCountedWhileRunning(t *testing.T) {
	const size = 96 << 10
	for _, tc := range []struct {
		name, action string
		hold         byte
		prepare      func(r *rig)                // файлы до операции
		arrived      func(r *rig) (int64, error) // файл в месте назначения
	}{
		{
			name: "upload", action: "upload", hold: reqWrite,
			prepare: func(r *rig) { r.localFile("data.bin", size) },
			arrived: func(r *rig) (int64, error) {
				info, err := r.remoteStat("data.bin")
				if err != nil {
					return 0, err
				}
				return info.Size(), nil
			},
		},
		{
			name: "download", action: "download", hold: reqRead,
			prepare: func(r *rig) { r.seed("data.bin", size) },
			arrived: func(r *rig) (int64, error) {
				info, err := os.Stat(filepath.Join(r.local, "data.bin"))
				if err != nil {
					return 0, err
				}
				return info.Size(), nil
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				tc.prepare(r)
				fired := make(chan struct{}, 1)
				var opened atomic.Pointer[pipeChannel]
				w := r.worker(dialerHolding(r, tc.hold, fired, &opened))

				done := startOp(w, r.job(fileRequest{ID: 1, Action: tc.action, Name: "data.bin"}))
				awaitSignal(t, fired, "запрос передачи")
				if n := r.guard.transfers(); n != 1 {
					t.Fatalf("во время передачи в учёте %d, ожидалась одна", n)
				}
				opened.Load().gate.release()
				awaitSignal(t, done, "завершение передачи")

				if res := r.stream.result(t, 1); res.Cancelled || res.Error != "" {
					t.Fatalf("итог: %+v", res)
				}
				if n := r.guard.transfers(); n != 0 {
					t.Fatalf("после передачи в учёте осталось %d", n)
				}
				if got, err := tc.arrived(r); err != nil || got != size {
					t.Fatalf("файл в месте назначения: %d байт, %v", got, err)
				}
				if ch := curChannel(t, w); ch.kills.Load() != 0 {
					t.Fatalf("живой канал остановлен: kills=%d", ch.kills.Load())
				}
			})
		})
	}
}

// До начала передачи учёта нет: list, mkdir, rename и remove передачами не
// считаются, диалог выбора файла и открытие канала — тоже. Учёт появляется
// ровно с обращением к remotefs, после выбора пути.
func TestTransferNotCountedBeforeStart(t *testing.T) {
	t.Run("операции без передачи", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t)
			fired := make(chan struct{}, 1)
			var opened atomic.Pointer[pipeChannel]
			w := r.worker(dialerHolding(r, reqRealpath, fired, &opened))

			done := startOp(w, r.job(fileRequest{ID: 1, Action: "list"}))
			awaitSignal(t, fired, "запрос каталога")
			if n := r.guard.transfers(); n != 0 {
				t.Fatalf("list числится передачей: %d", n)
			}
			opened.Load().gate.release()
			awaitSignal(t, done, "list")

			for _, req := range []fileRequest{
				{ID: 2, Action: "mkdir", Name: "new"},
				{ID: 3, Action: "rename", Name: "new", NewName: "renamed"},
				{ID: 4, Action: "remove", Name: "renamed"},
			} {
				if !awaitSignal(t, startOp(w, r.job(req)), "операция без передачи") {
					t.Fatalf("%s: worker остановился", req.Action)
				}
				if res := r.stream.result(t, req.ID); res.Cancelled || res.Error != "" {
					t.Fatalf("%s: %+v", req.Action, res)
				}
				if n := r.guard.transfers(); n != 0 {
					t.Fatalf("после %s в учёте %d", req.Action, n)
				}
			}
		})
	})
	t.Run("диалог выбора файла", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t)
			r.seed("data.bin", 96<<10)
			dialog := make(chan struct{})
			r.pick = func(req fileRequest) (string, error) {
				<-dialog
				return r.pickDefault(req)
			}
			fired := make(chan struct{}, 1)
			var opened atomic.Pointer[pipeChannel]
			w := r.worker(dialerHolding(r, reqRead, fired, &opened))

			done := startOp(w, r.job(fileRequest{ID: 1, Action: "download", Name: "data.bin"}))
			synctest.Wait() // операция точно в диалоге: канал открыт, передача не началась
			if n := r.guard.transfers(); n != 0 {
				t.Fatalf("диалог выбора файла числится передачей: %d", n)
			}
			close(dialog)
			awaitSignal(t, fired, "запрос передачи")
			if n := r.guard.transfers(); n != 1 {
				t.Fatalf("после выбора пути в учёте %d, ожидалась одна", n)
			}
			opened.Load().gate.release()
			awaitSignal(t, done, "download")
			if n := r.guard.transfers(); n != 0 {
				t.Fatalf("после передачи в учёте осталось %d", n)
			}
		})
	})
	t.Run("открытие канала", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t)
			r.seed("data.bin", 96<<10)
			fired := make(chan struct{}, 1)
			var opened atomic.Pointer[pipeChannel]
			d := dialerHolding(r, reqRead, fired, &opened)
			d.block = make(chan struct{}) // сервер не подтверждает канал
			w := r.worker(d)

			done := startOp(w, r.job(fileRequest{ID: 1, Action: "download", Name: "data.bin"}))
			synctest.Wait() // операция точно ждёт открытия канала
			if n := r.guard.transfers(); n != 0 {
				t.Fatalf("открытие канала числится передачей: %d", n)
			}
			close(d.block)
			awaitSignal(t, fired, "запрос передачи")
			if n := r.guard.transfers(); n != 1 {
				t.Fatalf("после открытия канала и выбора пути в учёте %d, ожидалась одна", n)
			}
			opened.Load().gate.release()
			awaitSignal(t, done, "download")
			if n := r.guard.transfers(); n != 0 {
				t.Fatalf("после передачи в учёте осталось %d", n)
			}
		})
	})
}

// Штатная отмена: пока идёт льготная очистка, передача остаётся под защитой
// — окно всё ещё требует подтверждения; завершённая очистка снимает учёт.
func TestTransferStaysCountedDuringCancelGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("data.bin", 96<<10)
		fired := make(chan struct{}, 1)
		var opened atomic.Pointer[pipeChannel]
		w := r.worker(dialerHolding(r, reqRead, fired, &opened))

		dl := r.job(fileRequest{ID: 1, Action: "download", Name: "data.bin"})
		done := startOp(w, dl)
		awaitSignal(t, fired, "запрос передачи")
		dl.cancel()
		synctest.Wait() // отмена принята, worker ждёт штатной очистки
		if n := r.guard.transfers(); n != 1 {
			t.Fatalf("во время штатной отмены в учёте %d, ожидалась одна", n)
		}

		opened.Load().gate.release() // сеть ожила: очистка уложилась в льготное время
		awaitSignal(t, done, "download")
		if res := r.stream.result(t, 1); !res.Cancelled || res.Error != "" {
			t.Fatalf("итог штатной отмены: %+v", res)
		}
		if n := r.guard.transfers(); n != 0 {
			t.Fatalf("после штатной отмены в учёте осталось %d", n)
		}
		if len(w.hung) != 0 {
			t.Fatalf("штатная отмена не оставляет зависших: %d", len(w.hung))
		}
		if _, err := os.Stat(filepath.Join(r.local, "data.bin")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("неполный локальный файл не убран: %v", err)
		}
	})
}

// Принудительная остановка: worker не ждёт брошенную горутину и сразу
// снимает передачу с учёта — зависший канал сам по себе не требует
// подтверждения выхода. Поздний выход брошенной операции счётчик не меняет
// и не снимает чужую передачу.
func TestTransferStuckAbortReleasesAndLateExitIsHarmless(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("first.bin", 96<<10)
		r.seed("second.bin", 96<<10)
		fired := make(chan struct{}, 1)
		var opened atomic.Pointer[pipeChannel]
		w := r.worker(dialerHolding(r, reqRead, fired, &opened))

		// Зависшее скачивание: отмена не очистилась за льготное время.
		stuck := r.job(fileRequest{ID: 1, Action: "download", Name: "first.bin"})
		done := startOp(w, stuck)
		awaitSignal(t, fired, "запрос передачи")
		if n := r.guard.transfers(); n != 1 {
			t.Fatalf("до отмены в учёте %d, ожидалась одна", n)
		}
		stuck.cancel()
		start := time.Now()
		awaitSignal(t, done, "принудительная остановка")
		if got := time.Since(start); got < gracePeriod {
			t.Fatalf("принудительная отмена заняла %v: льготное время %v не прошло", got, gracePeriod)
		}
		if res := r.stream.result(t, 1); res.Cancelled || res.Error != errSFTPCancelStuck.Error() {
			t.Fatalf("итог принудительной остановки: %+v", res)
		}
		if n := r.guard.transfers(); n != 0 {
			t.Fatalf("после принудительной остановки в учёте %d: брошенную горутину не ждут", n)
		}
		abandoned := opened.Load()

		// Новая передача на новом канале считается; поздний выход старой
		// операции (peer ожил) его не снимает.
		done2 := startOp(w, r.job(fileRequest{ID: 2, Action: "download", Name: "second.bin"}))
		awaitSignal(t, fired, "запрос второй передачи")
		if n := r.guard.transfers(); n != 1 {
			t.Fatalf("вторая передача в учёте %d, ожидалась одна", n)
		}
		abandoned.gate.release()
		synctest.Wait() // брошенная операция вышла и опубликовала поздний итог
		if n := r.guard.transfers(); n != 1 {
			t.Fatalf("после позднего выхода старой операции в учёте %d, ожидалась одна", n)
		}
		if r.stream.mentionsAfterResult(1) {
			t.Fatalf("после итога зависшей операции ушёл кадр:\n%s", r.stream.dump())
		}

		opened.Load().gate.release()
		awaitSignal(t, done2, "вторая передача")
		if res := r.stream.result(t, 2); res.Cancelled || res.Error != "" {
			t.Fatalf("итог второй передачи: %+v", res)
		}
		if n := r.guard.transfers(); n != 0 {
			t.Fatalf("после второй передачи в учёте осталось %d", n)
		}
	})
}

// Закрытие вкладки: worker с рабочими таймингами (newSftpWorker — так
// runFiles собирает его для вкладки) прекращает операцию, не отвечая во
// фронтенд, и снимает передачу с учёта — закрытая вкладка не держит ложной
// активности и не требует подтверждения выхода.
func TestTransferReleasedOnTabClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("data.bin", 96<<10)
		fired := make(chan struct{}, 1)
		var opened atomic.Pointer[pipeChannel]
		w := newSftpWorker(r.stream, dialerHolding(r, reqRead, fired, &opened), newExitGuard(nil, nil))
		w.pick = func(_ application.Window, req fileRequest) (string, error) { // нативный диалог не нужен
			return r.pickDefault(req)
		}

		done := startOp(w, r.job(fileRequest{ID: 1, Action: "download", Name: "data.bin"}))
		awaitSignal(t, fired, "запрос передачи")
		if n := w.guard.transfers(); n != 1 {
			t.Fatalf("передача вкладки не числится на учёте окна: %d", n)
		}

		r.stream.cancel() // вкладка закрылась
		if awaitSignal(t, done, "операция закрытой вкладки") {
			t.Fatal("worker закрытой вкладки продолжил работу")
		}
		if n := w.guard.transfers(); n != 0 {
			t.Fatalf("после закрытия вкладки в учёте осталось %d", n)
		}
		if r.stream.finished(1) {
			t.Fatalf("после закрытия вкладки ушёл итог операции:\n%s", r.stream.dump())
		}
		if ch := opened.Load(); ch == nil || ch.kills.Load() != 1 {
			t.Fatalf("канал зависшей передачи должен быть остановлен при закрытии вкладки: %v", ch)
		}
	})
}

// После принятого решения закрыть окно новая передача не начинается: путь
// выбирается, но на сервер не уходит ни одного запроса передачи, файлы по
// обе стороны не создаются, канал остаётся живым, панель получает отказ.
func TestTransferRefusedAfterExitDecision(t *testing.T) {
	for _, tc := range []struct{ name, action string }{{"upload", "upload"}, {"download", "download"}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				r.seed("data.bin", 64<<10)
				r.localFile("upload.bin", 64<<10)
				var picks atomic.Int32
				r.pick = func(req fileRequest) (string, error) {
					picks.Add(1)
					return r.pickDefault(req)
				}
				var opened atomic.Pointer[pipeChannel]
				w := r.worker(dialerHolding(r, 0, nil, &opened))

				confirm, _ := instantConfirm(true)
				r.guard.confirm = confirm
				r.guard.windowClosing(application.NewWindowEvent()) // пользователь согласился выйти

				if !awaitSignal(t, startOp(w, r.job(fileRequest{ID: 1, Action: tc.action, Name: "data.bin"})), "операция") {
					t.Fatalf("%s: worker остановился", tc.action)
				}
				if picks.Load() != 1 {
					t.Fatalf("диалог выбора файла открыт %d раз, ожидался один", picks.Load())
				}
				if res := r.stream.result(t, 1); res.Cancelled || res.Error != errExitClosing.Error() {
					t.Fatalf("итог: %+v", res)
				}
				ch := opened.Load()
				if ch == nil || ch.server.requests.Load() != 1 {
					t.Fatalf("на сервер ушли запросы передачи: %v", ch)
				}
				if _, err := r.remoteStat("upload.bin"); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("на сервере появился файл: %v", err)
				}
				if _, err := os.Stat(filepath.Join(r.local, "data.bin")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("появился локальный файл: %v", err)
				}
				if n := r.guard.transfers(); n != 0 {
					t.Fatalf("отказавшаяся передача числится: %d", n)
				}
				if curChannel(t, w) != ch || ch.kills.Load() != 0 {
					t.Fatalf("здоровый канал пострадал от отказа: kills=%d", ch.kills.Load())
				}
			})
		})
	}
}

// Неудачная передача снимает учёт: имя занято на сервере, локальный путь
// занят, диалог выбора файла не открылся или отменён — счётчик пуст.
func TestTransferErrorReleasesCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.seed("taken.bin", 16)
		r.localFile("taken.bin", 16)
		r.seed("busy.bin", 16)
		if err := os.WriteFile(filepath.Join(r.local, "busy.bin"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		d := dialerHolding(r, 0, nil, &atomic.Pointer[pipeChannel]{})
		w := r.worker(d)

		for _, req := range []fileRequest{
			{ID: 1, Action: "upload"},                     // на сервере уже есть taken.bin
			{ID: 2, Action: "download", Name: "busy.bin"}, // локальный путь занят
		} {
			if !awaitSignal(t, startOp(w, r.job(req)), "неудачная передача") {
				t.Fatalf("%s: worker остановился", req.Action)
			}
			if res := r.stream.result(t, req.ID); res.Cancelled || res.Listing != nil || res.Error == "" {
				t.Fatalf("%s: итог %+v, ожидалась ошибка", req.Action, res)
			}
			if n := r.guard.transfers(); n != 0 {
				t.Fatalf("после ошибки %s в учёте %d", req.Action, n)
			}
		}

		for i, pickErr := range []error{errors.New("диалог не открылся"), nil} {
			r.pick = func(fileRequest) (string, error) { return "", pickErr }
			w := r.worker(d)
			req := fileRequest{ID: 10 + i, Action: "download", Name: "taken.bin"}
			if !awaitSignal(t, startOp(w, r.job(req)), "передача без пути") {
				t.Fatalf("операция %d: worker остановился", req.ID)
			}
			res := r.stream.result(t, req.ID)
			if pickErr != nil {
				if res.Cancelled || res.Error != "Ошибка выбора файла: диалог не открылся" {
					t.Fatalf("итог при ошибке диалога: %+v", res)
				}
			} else if !res.Cancelled || res.Error != "" {
				t.Fatalf("итог при отмене диалога: %+v", res)
			}
			if n := r.guard.transfers(); n != 0 {
				t.Fatalf("после отказа диалога в учёте %d", n)
			}
		}
	})
}

// Две вкладки с передачами на одном учёте: закрытие одной вкладки снимает
// только её передачу; пока идёт вторая, окно требует подтверждения, и отказ
// сохраняет её; с последней передачей окно закрывается без вопроса.
func TestTransfersOfTwoTabsShareGuard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := newRig(t), newRig(t)
		a.seed("data.bin", 96<<10)
		b.localFile("data.bin", 96<<10)
		g := newExitGuard(nil, nil)
		a.guard, b.guard = g, g
		firedA, firedB := make(chan struct{}, 1), make(chan struct{}, 1)
		var openedA, openedB atomic.Pointer[pipeChannel]
		wa := a.worker(dialerHolding(a, reqRead, firedA, &openedA))
		wb := b.worker(dialerHolding(b, reqWrite, firedB, &openedB))

		doneA := startOp(wa, a.job(fileRequest{ID: 1, Action: "download", Name: "data.bin"}))
		doneB := startOp(wb, b.job(fileRequest{ID: 1, Action: "upload"}))
		awaitSignal(t, firedA, "запрос первой передачи")
		awaitSignal(t, firedB, "запрос второй передачи")
		if n := g.transfers(); n != 2 {
			t.Fatalf("две вкладки с передачами: в учёте %d, ожидалось 2", n)
		}

		a.stream.cancel() // вкладка A закрылась, передача B идёт в скрытой вкладке
		if awaitSignal(t, doneA, "операция вкладки A") {
			t.Fatal("worker закрытой вкладки продолжил работу")
		}
		if n := g.transfers(); n != 1 {
			t.Fatalf("после закрытия одной вкладки в учёте %d, ожидалась одна", n)
		}

		p := newPromptStub()
		g.confirm = p.confirm
		event, done := closeWindow(g)
		if n := awaitSignal(t, p.shown, "диалог"); n != 1 {
			t.Fatalf("в диалоге %d передач, ожидалась одна", n)
		}
		p.answer <- false
		awaitSignal(t, done, "закрытие после отказа")
		if !event.IsCancelled() {
			t.Fatal("отказ не остановил закрытие")
		}
		if n := g.transfers(); n != 1 {
			t.Fatalf("после отказа в учёте %d, ожидалась одна", n)
		}

		openedB.Load().gate.release()
		awaitSignal(t, doneB, "вторая передача")
		if res := b.stream.result(t, 1); res.Cancelled || res.Error != "" {
			t.Fatalf("итог второй передачи: %+v", res)
		}
		if n := g.transfers(); n != 0 {
			t.Fatalf("после последней передачи в учёте %d", n)
		}
		last := application.NewWindowEvent()
		g.windowClosing(last)
		if last.IsCancelled() || p.calls.Load() != 1 {
			t.Fatalf("закрытие без передач: отменено=%v, диалогов %d", last.IsCancelled(), p.calls.Load())
		}
	})
}
