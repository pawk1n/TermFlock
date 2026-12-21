//go:build !windows

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// В Wails кнопки подписаны явно, поэтому подсказка для Windows не нужна.
func exitPrompt(active int) string {
	return exitBody(active)
}

// confirmExit — штатный вопрос Wails с русскими кнопками для платформ без
// нативного MessageBox.
//
// Диалог отвечает позже, из потока интерфейса, поэтому подтверждение
// возвращает answered=false: хук отменяет текущее закрытие, а после
// согласия закрытие повторяется здесь — уже без вопроса, потому что решение
// запомнено в guard. «Остаться» — кнопка по умолчанию и отмена: Enter,
// Esc и закрытие диалога сохраняют окно и передачи; Wails сводит закрытие
// диалога к кнопке-отмене.
func confirmExit(window application.Window) exitConfirm {
	return func(active int, reply func(leave bool)) bool {
		dialog := application.Get().Dialog.Question().
			SetTitle(exitTitle).
			SetMessage(exitPrompt(active)).
			AttachToWindow(window)
		stay := dialog.AddButton("Остаться").SetAsDefault().SetAsCancel()
		stay.OnClick(func() { reply(false) })
		leave := dialog.AddButton("Прервать и выйти")
		leave.OnClick(func() {
			reply(true)
			window.Close() // то же закрытие, теперь без предупреждения
		})
		dialog.Show()
		return false
	}
}
