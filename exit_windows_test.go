//go:build windows

package main

import (
	"strings"
	"testing"
)

// Текст MessageBox называет его кнопки: «ОК» — единственный способ
// подтвердить выход, «Отмена» — безопасный выбор. Фраза одна для любого
// числа передач и добавляется к общей части.
func TestExitPromptNamesMessageBoxButtons(t *testing.T) {
	t.Parallel()
	for _, n := range []int{1, 2, 21} {
		prompt := exitPrompt(n)
		if !strings.HasPrefix(prompt, exitBody(n)) {
			t.Errorf("текст для %d не начинается с общей части: %s", n, prompt)
		}
		for _, want := range []string{
			"Нажмите «ОК», чтобы прервать их и выйти.",
			"«Отмена» — вернуться к работе.",
		} {
			if !strings.Contains(prompt, want) {
				t.Errorf("текст для %d не содержит %q: %s", n, want, prompt)
			}
		}
	}
}
