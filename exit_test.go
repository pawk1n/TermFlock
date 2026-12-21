package main

import (
	"fmt"
	"strings"
	"testing"
)

// Общая часть текста не склоняется по числу: 1, 2 и 21 отличаются только
// цифрой; предупреждение о прерывании и неполных файлах на обеих сторонах
// присутствует всегда; названий кнопок в ней нет — их добавляет платформа.
func TestExitBody(t *testing.T) {
	t.Parallel()
	for _, n := range []int{1, 2, 21} {
		text := exitBody(n)
		for _, want := range []string{
			fmt.Sprintf("Активных передач SFTP: %d.", n),
			"Закрытие окна прервёт их",
			"неполные файлы могут остаться на компьютере или на сервере",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("текст для %d не содержит %q: %s", n, want, text)
			}
		}
		for _, unwanted := range []string{"«ОК»", "«Отмена»"} {
			if strings.Contains(text, unwanted) {
				t.Errorf("общая часть называет кнопку %q, которой нет на части платформ: %s", unwanted, text)
			}
		}
	}
	// Различие между числами — только цифра: согласованных форм нет.
	one := exitBody(1)
	for _, n := range []int{2, 5, 21, 100} {
		want := strings.Replace(one, "SFTP: 1.", fmt.Sprintf("SFTP: %d.", n), 1)
		if got := exitBody(n); got != want {
			t.Errorf("текст для %d отличается от текста для 1 не только цифрой:\n%s\n%s", n, got, want)
		}
	}
}

// Заголовок — название подтверждения, а не вопрос к пользователю.
func TestExitTitle(t *testing.T) {
	t.Parallel()
	if exitTitle != "TermFlock — подтверждение выхода" {
		t.Fatalf("заголовок: %q", exitTitle)
	}
}
