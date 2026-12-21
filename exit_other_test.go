//go:build !windows

package main

import (
	"strings"
	"testing"
)

// Текст вопроса Wails — только общая часть: подписи кнопок задаёт
// AddButton («Остаться», «Прервать и выйти»), названий кнопок MessageBox
// здесь нет.
func TestExitPromptNamesNoMessageBoxButtons(t *testing.T) {
	t.Parallel()
	for _, n := range []int{1, 2, 21} {
		prompt := exitPrompt(n)
		if prompt != exitBody(n) {
			t.Errorf("текст для %d выходит за общую часть: %s", n, prompt)
		}
		for _, unwanted := range []string{"«ОК»", "«Отмена»"} {
			if strings.Contains(prompt, unwanted) {
				t.Errorf("текст для %d называет кнопку %q, которой нет в вопросе Wails: %s", n, unwanted, prompt)
			}
		}
	}
}
