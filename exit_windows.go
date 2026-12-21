//go:build windows

package main

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

// winIDOK — ответ MessageBox на кнопку «ОК» (winuser.h; в x/sys/windows не
// объявлен). «Отмена», Esc, Alt+F4 и крестик диалога дают IDCANCEL.
const winIDOK = 1

// exitPrompt — текст MessageBox: общая часть и явные названия его кнопок.
// «Отмена» — безопасный выбор по умолчанию (MB_DEFBUTTON2).
func exitPrompt(active int) string {
	return exitBody(active) +
		"\n\nНажмите «ОК», чтобы прервать их и выйти. «Отмена» — вернуться к работе."
}

// confirmExit — модальный MessageBox, привязанный к главному окну.
//
// Штатный Question из Wails здесь не годится: с русскими подписями кнопок
// он идёт через TaskDialogIndirect, а без него — через MessageBox
// MB_YESNO, где безопасная кнопка по умолчанию ставится только подписью
// «No» (dialogs_windows.go). Enter тогда мог бы подтвердить выход. Нативный
// MessageBox с MB_OKCANCEL|MB_DEFBUTTON2 делает безопасной «Отмену»: Enter,
// Esc, Alt+F4 и крестик диалога возвращают IDCANCEL, и только явное
// нажатие «ОК» разрешает выход. Любой другой результат, включая ошибку
// показа, окно сохраняет.
//
// Диалог показывается в потоке интерфейса через InvokeSync: хук
// WindowClosing идёт своей горутиной и не занимает её, а замок guard на
// время диалога не держится.
func confirmExit(window application.Window) exitConfirm {
	return func(active int, reply func(leave bool)) bool {
		text, err := windows.UTF16PtrFromString(exitPrompt(active))
		var caption *uint16
		if err == nil {
			caption, err = windows.UTF16PtrFromString(exitTitle)
		}
		if err != nil {
			reply(false) // текст не преобразуется: окно и передачи сохраняются
			return true
		}
		// Владелец диалога — главное окно: пока диалог открыт, оно недоступно
		// для ввода, и диалог держится поверх него.
		var owner windows.HWND
		if native := window.NativeWindow(); native != nil {
			owner = windows.HWND(native)
		}
		var answer int32
		application.InvokeSync(func() {
			answer, _ = windows.MessageBox(owner, text, caption,
				windows.MB_OKCANCEL|windows.MB_DEFBUTTON2|windows.MB_ICONWARNING|windows.MB_SETFOREGROUND)
		})
		reply(answer == winIDOK) // выход — только явное «ОК»
		return true
	}
}
