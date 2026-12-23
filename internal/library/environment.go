package library

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// labelNameMax — максимум кодовых точек в имени метки окружения.
const labelNameMax = 16

// checkLabel проверяет метку окружения профиля или папки и возвращает имя и
// цвет после trim. Пресеты знает только клиент: для сервера любое имя
// подчиняется одним правилам. Метка либо задана целиком, либо отсутствует
// (оба значения пусты); прочие сочетания не сохраняются.
func checkLabel(name, color string) (string, string, error) {
	name, color = strings.TrimSpace(name), strings.TrimSpace(color)
	switch {
	case name == "" && color == "":
		return "", "", nil
	case name == "":
		return "", "", errors.New("укажите имя метки окружения или уберите цвет")
	case color == "":
		return "", "", errors.New("укажите цвет метки окружения или уберите имя")
	}
	if !utf8.ValidString(name) {
		return "", "", errors.New("имя метки окружения содержит недопустимые символы")
	}
	if utf8.RuneCountInString(name) > labelNameMax {
		return "", "", fmt.Errorf("имя метки окружения должно содержать не более %d символов", labelNameMax)
	}
	for _, r := range name {
		if !validLabelRune(r) {
			return "", "", errors.New("имя метки окружения содержит недопустимые символы")
		}
	}
	if !validLabelColor(color) {
		return "", "", errors.New("цвет метки окружения должен быть в формате #RRGGBB")
	}
	return name, color, nil
}

// validLabelRune отбрасывает управляющие символы (Cc), невидимые
// format-символы (Cf: bidi-управление, ZWSP, ZWJ, BOM) и разделители строк
// и абзацев, чтобы метку нельзя было подменить или разбить на части.
func validLabelRune(r rune) bool {
	return !unicode.Is(unicode.Cc, r) && !unicode.Is(unicode.Cf, r) &&
		!unicode.Is(unicode.Zl, r) && !unicode.Is(unicode.Zp, r)
}

// validLabelColor допускает только #RRGGBB. Регистр hex-цифр сохраняется
// таким, каким его прислал клиент: снимок возвращает то, что сохранено.
func validLabelColor(color string) bool {
	if len(color) != 7 || color[0] != '#' {
		return false
	}
	_, err := hex.DecodeString(color[1:])
	return err == nil
}
