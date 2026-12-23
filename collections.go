package main

import "termflock/internal/library"

// Collections даёт интерфейсу локальные записи: шаблоны команд, сохранённые
// раскладки и закладки каталогов. Контракт JSON фиксирован: в ответе всегда
// items запрошенного вида ([] вместо null) и savedId после сохранения.
func (l *Library) Collections(req library.CollectionRequest) (library.CollectionResult, error) {
	store, err := l.open()
	if err != nil {
		return library.CollectionResult{Items: []library.Item{}}, err
	}
	return store.Collections(req)
}
