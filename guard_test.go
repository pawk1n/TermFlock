package main

// Тесты exitGuard — подтверждение закрытия окна при активных передачах.
// Подтверждение подменяется: «модальный» диалог блокирует горутину хука до
// решения теста, мгновенный отвечает сразу. Реальные окна и диалоги не
// показываются: хук получает событие application.WindowEvent напрямую.

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// promptStub — «модальный» диалог: сигналит о показе (число передач в
// тексте) и блокирует горутину хука, пока тест не ответит.
type promptStub struct {
	calls  atomic.Int32
	shown  chan int  // число передач, показанное в диалоге
	answer chan bool // решение теста
}

func newPromptStub() *promptStub {
	return &promptStub{shown: make(chan int, 1), answer: make(chan bool, 1)}
}

func (p *promptStub) confirm(active int, reply func(bool)) bool {
	p.calls.Add(1)
	p.shown <- active
	answer := <-p.answer // диалог открыт, пока тест не решит
	reply(answer)
	return true
}

// instantConfirm — диалог, отвечающий сразу заданным решением.
func instantConfirm(leave bool) (exitConfirm, *atomic.Int32) {
	calls := &atomic.Int32{}
	return func(_ int, reply func(bool)) bool {
		calls.Add(1)
		reply(leave)
		return true
	}, calls
}

// closeWindow — одна попытка закрытия окна: как у Wails, хук идёт в своей
// горутине и может блокироваться на диалоге, пока тест продолжает.
func closeWindow(g *exitGuard) (event *application.WindowEvent, done <-chan struct{}) {
	event = application.NewWindowEvent()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		g.windowClosing(event)
	}()
	return event, finished
}

// awaitSignal ждёт значение из канала до 2 секунд, чтобы сломанный тест не
// зависал (в пузыре synctest — до «таймаута» фейкового времени).
func awaitSignal[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		t.Fatalf("таймаут ожидания: %s", what)
		var zero T
		return zero
	}
}

// Передач нет — окно закрывается без диалога, как раньше; опоздавшая
// передача уже не начнётся.
func TestExitGuardClosesWithoutTransfers(t *testing.T) {
	p := newPromptStub()
	g := newExitGuard(p.confirm, nil)
	event, done := closeWindow(g)
	awaitSignal(t, done, "закрытие без передач")
	if event.IsCancelled() {
		t.Fatal("закрытие без передач отменено")
	}
	if p.calls.Load() != 0 {
		t.Fatalf("без передач показан диалог: %d", p.calls.Load())
	}
	// Решение закрыться принято под замком счётчика: передача, начавшаяся
	// в последний момент, получает отказ, а не обрывается вместе с окном.
	if g.enter() {
		t.Fatal("после решения закрыться начата новая передача")
	}
}

// Отказ сохраняет окно и передачи и ничего не решает окончательно: передачу
// можно начать, следующее закрытие снова спрашивает.
func TestExitGuardRefusalKeepsWindowAndTransfers(t *testing.T) {
	p := newPromptStub()
	g := newExitGuard(p.confirm, nil)
	g.enter()
	g.enter()

	event, done := closeWindow(g)
	if n := awaitSignal(t, p.shown, "диалог"); n != 2 {
		t.Fatalf("в диалоге %d передач, ожидалось 2", n)
	}
	p.answer <- false
	awaitSignal(t, done, "закрытие после отказа")
	if !event.IsCancelled() {
		t.Fatal("отказ не остановил закрытие")
	}
	if n := g.transfers(); n != 2 {
		t.Fatalf("после отказа в учёте %d передач, ожидалось 2", n)
	}
	if !g.enter() {
		t.Fatal("после отказа передачу нельзя начать")
	}
	g.leave()

	again, done := closeWindow(g)
	awaitSignal(t, p.shown, "повторный диалог")
	if p.calls.Load() != 2 {
		t.Fatalf("диалогов %d, ожидалось 2: отказ не отменяет следующие вопросы", p.calls.Load())
	}
	p.answer <- false
	awaitSignal(t, done, "закрытие после второго отказа")
	if !again.IsCancelled() {
		t.Fatal("второй отказ не остановил закрытие")
	}
}

// Явное согласие разрешает выход: событие не отменяется, повторное закрытие
// того же выхода идёт без второго предупреждения, новые передачи
// отклоняются.
func TestExitGuardConsentClosesWithoutSecondPrompt(t *testing.T) {
	p := newPromptStub()
	g := newExitGuard(p.confirm, nil)
	g.enter()
	g.enter()

	event, done := closeWindow(g)
	awaitSignal(t, p.shown, "диалог")
	p.answer <- true
	awaitSignal(t, done, "закрытие после согласия")
	if event.IsCancelled() {
		t.Fatal("согласие не закрыло окно")
	}
	if g.enter() {
		t.Fatal("после согласия начата новая передача")
	}
	again := application.NewWindowEvent()
	g.windowClosing(again)
	if again.IsCancelled() {
		t.Fatal("повторное закрытие после согласия отменено")
	}
	if p.calls.Load() != 1 {
		t.Fatalf("диалогов %d, ожидался один", p.calls.Load())
	}
}

// Повторные попытки закрытия, пока диалог открыт (крестик и Alt+F4 друг за
// другом, программный Close): второй диалог не открывается, ни одна
// попытка не закрывает окно молча, исход решает первый запрос.
func TestExitGuardRepeatedCloseDuringPrompt(t *testing.T) {
	for _, leave := range []bool{false, true} {
		p := newPromptStub()
		g := newExitGuard(p.confirm, nil)
		g.enter()
		first, firstDone := closeWindow(g)
		awaitSignal(t, p.shown, "диалог")

		var repeated []*application.WindowEvent
		var dones []<-chan struct{}
		for range 5 {
			event, done := closeWindow(g)
			repeated, dones = append(repeated, event), append(dones, done)
		}
		for i := range repeated {
			awaitSignal(t, dones[i], "повторная попытка закрытия")
			if !repeated[i].IsCancelled() {
				t.Fatalf("повторная попытка %d при открытом диалоге не отменена (согласие=%v)", i, leave)
			}
		}
		if p.calls.Load() != 1 {
			t.Fatalf("диалогов %d, ожидался один (согласие=%v)", p.calls.Load(), leave)
		}

		p.answer <- leave
		awaitSignal(t, firstDone, "первое закрытие")
		if leave {
			if first.IsCancelled() {
				t.Fatal("согласие: первое закрытие отменено")
			}
			if g.enter() {
				t.Fatal("после согласия начата новая передача")
			}
			continue
		}
		if !first.IsCancelled() {
			t.Fatal("отказ: первое закрытие не отменено")
		}
		// Отказ снял запрос: следующее закрытие снова спрашивает.
		next, done := closeWindow(g)
		awaitSignal(t, p.shown, "диалог после отказа")
		p.answer <- false
		awaitSignal(t, done, "закрытие")
		if p.calls.Load() != 2 || !next.IsCancelled() {
			t.Fatalf("после отказа диалогов %d, закрытие отменено=%v", p.calls.Load(), next.IsCancelled())
		}
	}
}

// Последняя передача завершилась, пока диалог открыт: после отказа
// следующее закрытие уже не предупреждает.
func TestExitGuardFinishDuringPrompt(t *testing.T) {
	p := newPromptStub()
	g := newExitGuard(p.confirm, nil)
	g.enter()
	event, done := closeWindow(g)
	awaitSignal(t, p.shown, "диалог")

	g.leave() // передача дошла до конца при открытом диалоге
	p.answer <- false
	awaitSignal(t, done, "закрытие после отказа")
	if !event.IsCancelled() {
		t.Fatal("отказ не остановил закрытие")
	}
	if n := g.transfers(); n != 0 {
		t.Fatalf("после завершения передачи в учёте осталось %d", n)
	}
	next := application.NewWindowEvent()
	g.windowClosing(next)
	if next.IsCancelled() || p.calls.Load() != 1 {
		t.Fatalf("закрытие без передач: отменено=%v, диалогов %d", next.IsCancelled(), p.calls.Load())
	}
}

// Диалог с отложенным ответом (платформы без модального MessageBox): текущее
// закрытие отменяется; пока ответа нет, повторные закрытия отменяются без
// второго диалога; решение приходит позже и окончательно.
func TestExitGuardDeferredAnswer(t *testing.T) {
	t.Run("согласие", func(t *testing.T) {
		var reply func(bool)
		calls := &atomic.Int32{}
		g := newExitGuard(func(_ int, r func(bool)) bool { calls.Add(1); reply = r; return false }, nil)
		g.enter()
		event := application.NewWindowEvent()
		g.windowClosing(event)
		if !event.IsCancelled() {
			t.Fatal("пока ответа нет, закрытие не отменено")
		}
		for range 3 {
			again := application.NewWindowEvent()
			g.windowClosing(again)
			if !again.IsCancelled() {
				t.Fatal("повторное закрытие при открытом диалоге не отменено")
			}
		}
		if calls.Load() != 1 {
			t.Fatalf("диалогов %d, ожидался один", calls.Load())
		}
		reply(true) // пользователь согласился; реализация диалога повторяет закрытие
		again := application.NewWindowEvent()
		g.windowClosing(again)
		if again.IsCancelled() || calls.Load() != 1 {
			t.Fatalf("после отложенного согласия: отменено=%v, диалогов %d", again.IsCancelled(), calls.Load())
		}
		if g.enter() {
			t.Fatal("после согласия начата новая передача")
		}
	})
	t.Run("отказ", func(t *testing.T) {
		var replies []func(bool)
		g := newExitGuard(func(_ int, r func(bool)) bool { replies = append(replies, r); return false }, nil)
		g.enter()
		event := application.NewWindowEvent()
		g.windowClosing(event)
		again := application.NewWindowEvent()
		g.windowClosing(again)
		if len(replies) != 1 || !event.IsCancelled() || !again.IsCancelled() {
			t.Fatalf("диалогов %d, отменены %v и %v", len(replies), event.IsCancelled(), again.IsCancelled())
		}
		replies[0](false)
		next := application.NewWindowEvent()
		g.windowClosing(next)
		if len(replies) != 2 || !next.IsCancelled() {
			t.Fatalf("после отложенного отказа диалогов %d, закрытие отменено=%v", len(replies), next.IsCancelled())
		}
		replies[1](false)
		if !g.enter() {
			t.Fatal("после отказа передачу нельзя начать")
		}
	})
}

// Быстрый отложенный ответ: на платформах без модального MessageBox
// callback с согласием и повторное закрытие успевают произойти до возврата
// диалога с answered=false. Договор соблюдается в любом случае: текущее
// событие отменяется, два разрешённых закрытия не уходят; повторное
// закрытие идёт без диалога.
func TestExitGuardFastDeferredConsentCancelsCurrentEvent(t *testing.T) {
	calls := &atomic.Int32{}
	g := newExitGuard(func(_ int, reply func(bool)) bool {
		calls.Add(1)
		reply(true)  // пользователь согласился до возврата диалога…
		return false // …но диалог отвечает с отсрочкой
	}, nil)
	g.enter()

	event := application.NewWindowEvent()
	g.windowClosing(event)
	if !event.IsCancelled() {
		t.Fatal("отложенный ответ не отменил текущее закрытие")
	}
	if !g.isClosing() {
		t.Fatal("согласие, пришедшее до возврата диалога, не запомнено")
	}
	if g.enter() {
		t.Fatal("после согласия начата новая передача")
	}

	// Реализация повторила закрытие: оно разрешено и без второго диалога.
	again := application.NewWindowEvent()
	g.windowClosing(again)
	if again.IsCancelled() || calls.Load() != 1 {
		t.Fatalf("повторное закрытие: отменено=%v, диалогов %d", again.IsCancelled(), calls.Load())
	}
}

// Приложение завершается само (Quit, завершение работы): вопрос не задаётся,
// счётчик и решение не трогаются.
func TestExitGuardShutdownSkipsPrompt(t *testing.T) {
	p := newPromptStub()
	leaving := &atomic.Bool{}
	g := newExitGuard(p.confirm, leaving.Load)
	g.enter()
	leaving.Store(true)

	event := application.NewWindowEvent()
	g.windowClosing(event)
	if event.IsCancelled() || p.calls.Load() != 0 {
		t.Fatalf("завершение приложения: закрытие отменено=%v, диалогов %d", event.IsCancelled(), p.calls.Load())
	}
	if n := g.transfers(); n != 1 {
		t.Fatalf("счётчик передач изменён при завершении приложения: %d", n)
	}
	leaving.Store(false)
	if !g.enter() {
		t.Fatal("ложное завершение заблокировало передачи")
	}
}

// Без диалога выход не подтверждается: окно сохраняется, передачу всё ещё
// можно начать.
func TestExitGuardWithoutDialogRefuses(t *testing.T) {
	g := newExitGuard(nil, nil)
	g.enter()
	event := application.NewWindowEvent()
	g.windowClosing(event)
	if !event.IsCancelled() {
		t.Fatal("без диалога закрытие не отменено")
	}
	if n := g.transfers(); n != 1 {
		t.Fatalf("в учёте %d передач, ожидалась одна", n)
	}
	if !g.enter() {
		t.Fatal("после неподтверждённого выхода передачу нельзя начать")
	}
}

// Гонка закрытия и начала передачи: передача, живая в момент попытки
// закрытия, либо получает вопрос, либо окно закрывается в тот миг, когда
// передач ещё нет — и тогда опоздавшая получает отказ. Случая «передача
// началась, а окно закрылось без вопроса» нет.
func TestExitGuardCloseRacesWithStart(t *testing.T) {
	for i := range 1000 {
		leave := i%2 == 0
		confirm, calls := instantConfirm(leave)
		g := newExitGuard(confirm, nil)

		var started atomic.Bool
		hold := make(chan struct{}) // передача идёт, пока попытка закрытия не завершилась
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			if g.enter() {
				started.Store(true)
				<-hold
				g.leave()
			}
		}()
		go func() {
			defer wg.Done()
			g.windowClosing(application.NewWindowEvent())
			close(hold)
		}()
		wg.Wait()

		prompted := calls.Load() > 0
		if started.Load() && !prompted {
			t.Fatalf("итерация %d: передача началась, а окно закрылось без подтверждения", i)
		}
		if n := g.transfers(); n != 0 {
			t.Fatalf("итерация %d: после выхода в учёте осталась передача: %d", i, n)
		}
		if prompted && !leave && g.isClosing() {
			t.Fatalf("итерация %d: отказ в подтверждении решил закрыть окно", i)
		}
	}
}
