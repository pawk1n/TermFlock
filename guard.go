package main

// Подтверждение закрытия единственного окна при активных передачах SFTP.
//
// Крестик, Alt+F4 и штатный Close раньше закрывали окно сразу: потоки вкладок
// обрывались, передача прекращалась без штатной очистки, и неполный файл мог
// остаться на компьютере или на сервере — без единого предупреждения.
//
// exitGuard считает живые передачи всех вкладок, включая скрытые. Передачу
// регистрирует сама операция (transfer.go) — после выбора локального пути и
// до первого обращения к серверу — и снимает с учёта, когда передача
// завершилась или worker остановил её принудительно. Хук WindowClosing
// решает: передач нет — окно закрывается как раньше; есть — выход требует
// явного согласия (exit_windows.go, exit_other.go).
//
// Счётчик и решение закрыться живут под одним замком, поэтому «окно
// закрывается» и «передача началась» упорядочены: после решения закрыться
// новая передача получает отказ и не будет оборвана молча. Замок не держится
// на время диалога и не занимается операциями: они лишь коротко заходят под
// него в начале и в конце передачи.

import (
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// exitConfirm спрашивает пользователя, прервать ли active передач и выйти.
// reply вызывается ровно один раз с решением: true — прервать и выйти.
//
// Модальный диалог отвечает до возврата и возвращает true — тогда окно
// закрывает само событие WindowClosing. Диалог с отложенным ответом
// возвращает false: текущее закрытие отменяется — даже если решение уже
// успело прийти в reply, — а после согласия реализация сама повторяет
// закрытие.
type exitConfirm func(active int, reply func(leave bool)) (answered bool)

// exitGuard — учёт живых передач окна и решение закрыться.
type exitGuard struct {
	mu        sync.Mutex
	active    int  // живые передачи всех вкладок, включая скрытые
	closing   bool // решение закрыться принято: новые передачи не начинаются
	prompting bool // подтверждение ждёт ответа пользователя

	confirm exitConfirm // диалог выхода; nil — выход не подтверждается
	leaving func() bool // приложение уже завершается; nil — нет
}

// newExitGuard создаёт учёт передач окна.
func newExitGuard(confirm exitConfirm, leaving func() bool) *exitGuard {
	return &exitGuard{confirm: confirm, leaving: leaving}
}

// appGuard — единственный экземпляр на приложение: окно одно, а считаются
// передачи всех вкладок. main связывает его с окном до запуска; worker'ы
// вкладок получают его в runFiles (sftp.go), тесты — явно.
var appGuard = newExitGuard(nil, nil)

// enter ставит живую передачу на учёт; false — окно закрывается, передачу
// начинать нельзя.
func (g *exitGuard) enter() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closing {
		return false
	}
	g.active++
	return true
}

// leave снимает передачу с учёта — по одному вызову на каждый успешный
// enter, каким бы путём передача ни закончилась.
func (g *exitGuard) leave() {
	g.mu.Lock()
	g.active--
	g.mu.Unlock()
}

// transfers — число передач на учёте.
func (g *exitGuard) transfers() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.active
}

// windowClosing — хук events.Common.WindowClosing (RegisterHook). Хуки
// выполняются в самом событии до закрытия, и Cancel его останавливает;
// слушатель OnWindowEvent это уже не может. Wails вызывает хук в отдельной
// горутине на каждую попытку закрытия, поэтому повторные попытки приходят
// параллельно с открытым диалогом.
func (g *exitGuard) windowClosing(event *application.WindowEvent) {
	if g.isLeaving() {
		return // приложение завершается само (Quit, конец сеанса): не спрашивать
	}
	g.mu.Lock()
	active := g.active
	switch {
	case g.closing:
		g.mu.Unlock()
		return // выход уже разрешён: повторного предупреждения нет
	case g.prompting:
		// Подтверждение уже на экране: второй диалог не открывается, а
		// закрыть окно молча нельзя — исход решит первый запрос.
		g.mu.Unlock()
		event.Cancel()
		return
	case active == 0:
		// Передач нет: окно закрывается как раньше. Решение фиксируется
		// здесь же, под замком счётчика: передача, начавшаяся в последний
		// момент, получит отказ, а не будет молча оборвана вместе с окном.
		g.closing = true
		g.mu.Unlock()
		return
	}
	g.prompting = true
	g.mu.Unlock()

	// Замок отпущен: передачи завершаются и вкладки закрываются, пока
	// диалог открыт. Модальный ответ получен здесь: согласие закрывает окно
	// этим же событием, отказ или ошибка показа отменяют его. Отложенный
	// ответ отменяет событие всегда: решение придёт в decided, и реализация
	// диалога сама повторит закрытие — даже если оно уже успело прийти
	// до возврата диалога.
	if g.ask(active) && g.isClosing() {
		return // согласие получено: это событие и закрывает окно
	}
	event.Cancel()
}

// ask показывает диалог и возвращает, ответил ли он до возврата (см.
// exitConfirm); без диалога выход не подтверждается.
func (g *exitGuard) ask(active int) bool {
	if g.confirm == nil {
		g.decided(false)
		return true
	}
	return g.confirm(active, g.decided)
}

// decided — ответ пользователя; реализация диалога вызывает reply ровно один
// раз за запрос. Согласие окончательно: окно закрывается, новые передачи не
// начинаются. Отказ ничего не меняет — следующее закрытие спросит снова.
func (g *exitGuard) decided(leave bool) {
	g.mu.Lock()
	g.prompting = false
	if leave {
		g.closing = true
	}
	g.mu.Unlock()
}

func (g *exitGuard) isClosing() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.closing
}

func (g *exitGuard) isLeaving() bool {
	return g.leaving != nil && g.leaving()
}
