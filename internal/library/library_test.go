package library

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func apply(t *testing.T, s *Store, req Request) Snapshot {
	t.Helper()
	snap, err := s.Apply(req)
	if err != nil {
		t.Fatalf("Apply(%q): %v", req.Action, err)
	}
	if snap.Profiles == nil || snap.Folders == nil {
		t.Fatalf("Apply(%q): снимок содержит nil-массивы", req.Action)
	}
	return snap
}

func applyErr(t *testing.T, s *Store, req Request) error {
	t.Helper()
	snap, err := s.Apply(req)
	if err == nil {
		t.Fatalf("Apply(%q): ожидалась ошибка, получен снимок %+v", req.Action, snap)
	}
	return err
}

func profile(name, host string) Profile {
	return Profile{Name: name, Host: host, Port: 22, User: "root", Auth: AuthPassword}
}

func findProfile(t *testing.T, snap Snapshot, id int64) Profile {
	t.Helper()
	for _, p := range snap.Profiles {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("профиль %d не найден в снимке: %+v", id, snap.Profiles)
	return Profile{}
}

func TestCRUD(t *testing.T) {
	s := open(t)

	snap := apply(t, s, Request{Action: ActionList})
	if len(snap.Profiles) != 0 || len(snap.Folders) != 0 {
		t.Fatalf("пустая библиотека: %+v", snap)
	}

	// Создание папки.
	snap = apply(t, s, Request{Action: ActionSaveFolder, Folder: Folder{Name: "Прод"}})
	if len(snap.Folders) != 1 || snap.Folders[0].Name != "Прод" || snap.Folders[0].ID == 0 {
		t.Fatalf("saveFolder: %+v", snap.Folders)
	}
	folderID := snap.Folders[0].ID

	// Создание профиля (ID присваивается базой).
	p := profile("router", "10.0.0.1")
	p.FolderID = folderID
	p.MFA = true
	snap = apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	if len(snap.Profiles) != 1 {
		t.Fatalf("ожидался 1 профиль: %+v", snap.Profiles)
	}
	got := findProfile(t, snap, snap.Profiles[0].ID)
	if got.ID == 0 || got.ID != snap.SavedID || got.FolderID != folderID || !got.MFA || got.LastUsed != 0 {
		t.Fatalf("saveProfile (создание): %+v", got)
	}

	// Создание второго профиля и проверка сортировки по имени.
	apply(t, s, Request{Action: ActionSaveProfile, Profile: profile("alpha", "10.0.0.2")})
	snap = apply(t, s, Request{Action: ActionList})
	if snap.Profiles[0].Name != "alpha" || snap.Profiles[1].Name != "router" {
		t.Fatalf("сортировка по имени: %+v", snap.Profiles)
	}

	// Обновление профиля: меняются поля, lastUsed не задаётся клиентом.
	p.ID = got.ID
	p.Host = "10.0.0.9"
	p.LastUsed = 12345
	snap = apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	got = findProfile(t, snap, got.ID)
	if got.Host != "10.0.0.9" || got.LastUsed != 0 {
		t.Fatalf("saveProfile (обновление): %+v", got)
	}

	// Переименование папки.
	snap = apply(t, s, Request{Action: ActionSaveFolder, Folder: Folder{ID: folderID, Name: "Сети"}})
	if len(snap.Folders) != 1 || snap.Folders[0].Name != "Сети" {
		t.Fatalf("saveFolder (обновление): %+v", snap.Folders)
	}

	// Удаление профиля.
	snap = apply(t, s, Request{Action: ActionDeleteProfile, ID: got.ID})
	if len(snap.Profiles) != 1 {
		t.Fatalf("deleteProfile: %+v", snap.Profiles)
	}
}

func TestPersistenceOnReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	fSnap := apply(t, s, Request{Action: ActionSaveFolder, Folder: Folder{Name: "prod"}})
	folderID := fSnap.Folders[0].ID
	p := profile("router", "10.0.0.1")
	p.FolderID = folderID
	snap := apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	id := snap.Profiles[0].ID

	want := time.Now().UnixMilli()
	apply(t, s, Request{Action: ActionTouch, ID: id})
	apply(t, s, Request{Action: ActionToggleFavorite, ID: id})
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	s, err = Open(path)
	if err != nil {
		t.Fatalf("повторное Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })

	snap = apply(t, s, Request{Action: ActionList})
	if len(snap.Profiles) != 1 || len(snap.Folders) != 1 {
		t.Fatalf("данные потеряны после переоткрытия: %+v", snap)
	}
	got := findProfile(t, snap, id)
	if got.FolderID != folderID || !got.Favorite {
		t.Fatalf("состояние профиля потеряно: %+v", got)
	}
	if got.LastUsed < want-1000 || got.LastUsed > time.Now().UnixMilli()+1000 {
		t.Fatalf("last_used не сохранён: %d", got.LastUsed)
	}
}

func TestFavoriteAndTouch(t *testing.T) {
	s := open(t)
	snap := apply(t, s, Request{Action: ActionSaveProfile, Profile: profile("a", "h1")})
	id := snap.Profiles[0].ID

	snap = apply(t, s, Request{Action: ActionToggleFavorite, ID: id})
	if !findProfile(t, snap, id).Favorite {
		t.Fatalf("toggleFavorite не включил избранное")
	}
	snap = apply(t, s, Request{Action: ActionToggleFavorite, ID: id})
	if findProfile(t, snap, id).Favorite {
		t.Fatalf("toggleFavorite не выключил избранное")
	}

	before := time.Now().UnixMilli()
	snap = apply(t, s, Request{Action: ActionTouch, ID: id})
	after := time.Now().UnixMilli()
	if lu := findProfile(t, snap, id).LastUsed; lu < before || lu > after {
		t.Fatalf("touch: last_used = %d, ожидалось в [%d, %d]", lu, before, after)
	}
}

func TestDeleteFolderMovesToRoot(t *testing.T) {
	s := open(t)
	snap := apply(t, s, Request{Action: ActionSaveFolder, Folder: Folder{Name: "prod"}})
	folderID := snap.Folders[0].ID

	p := profile("router", "10.0.0.1")
	p.FolderID = folderID
	snap = apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	id := snap.Profiles[0].ID

	snap = apply(t, s, Request{Action: ActionDeleteFolder, ID: folderID})
	if len(snap.Folders) != 0 {
		t.Fatalf("папка не удалена: %+v", snap.Folders)
	}
	if len(snap.Profiles) != 1 {
		t.Fatalf("профили удалены вместе с папкой: %+v", snap.Profiles)
	}
	if got := findProfile(t, snap, id); got.FolderID != 0 {
		t.Fatalf("профиль не перенесён в корень: %+v", got)
	}
}

func TestErrors(t *testing.T) {
	if _, err := Open(""); err == nil {
		t.Fatalf("Open с пустым путём должен вернуть ошибку")
	}

	s := open(t)
	snap := apply(t, s, Request{Action: ActionSaveProfile, Profile: profile("a", "h1")})
	id := snap.Profiles[0].ID
	fSnap := apply(t, s, Request{Action: ActionSaveFolder, Folder: Folder{Name: "prod"}})
	folderID := fSnap.Folders[0].ID
	// Вторая папка — для проверки переименования в дубликат.
	fSnap = apply(t, s, Request{Action: ActionSaveFolder, Folder: Folder{Name: "prod2"}})

	cases := []struct {
		name string
		req  Request
	}{
		{"неизвестное действие", Request{Action: "unknown"}},
		{"пустое имя профиля", Request{Action: ActionSaveProfile, Profile: profile("  ", "h")}},
		{"пустой хост", Request{Action: ActionSaveProfile, Profile: profile("a", "")}},
		{"логин в адресе", Request{Action: ActionSaveProfile, Profile: profile("a", "user@host")}},
		{"пустой пользователь", Request{Action: ActionSaveProfile, Profile: func() Profile {
			p := profile("a", "h")
			p.User = ""
			return p
		}()}},
		{"порт 0", Request{Action: ActionSaveProfile, Profile: func() Profile {
			p := profile("a", "h")
			p.Port = 0
			return p
		}()}},
		{"порт 65536", Request{Action: ActionSaveProfile, Profile: func() Profile {
			p := profile("a", "h")
			p.Port = 65536
			return p
		}()}},
		{"неизвестный auth", Request{Action: ActionSaveProfile, Profile: func() Profile {
			p := profile("a", "h")
			p.Auth = "token"
			return p
		}()}},
		{"key без пути", Request{Action: ActionSaveProfile, Profile: func() Profile {
			p := profile("a", "h")
			p.Auth = AuthKey
			return p
		}()}},
		{"keyPath при password", Request{Action: ActionSaveProfile, Profile: func() Profile {
			p := profile("a", "h")
			p.KeyPath = `C:\secrets\id_rsa`
			return p
		}()}},
		{"несуществующая папка", Request{Action: ActionSaveProfile, Profile: func() Profile {
			p := profile("a", "h")
			p.FolderID = 999
			return p
		}()}},
		{"обновление несуществующего профиля", Request{Action: ActionSaveProfile, Profile: func() Profile {
			p := profile("a", "h")
			p.ID = 999
			return p
		}()}},
		{"пустое имя папки", Request{Action: ActionSaveFolder, Folder: Folder{Name: " "}}},
		{"дубликат имени папки", Request{Action: ActionSaveFolder, Folder: Folder{Name: "prod"}}},
		{"переименование в дубликат", Request{Action: ActionSaveFolder, Folder: Folder{ID: folderID, Name: "prod2"}}},
		{"обновление несуществующей папки", Request{Action: ActionSaveFolder, Folder: Folder{ID: 999, Name: "x"}}},
		{"удаление несуществующего профиля", Request{Action: ActionDeleteProfile, ID: 999}},
		{"удаление несуществующей папки", Request{Action: ActionDeleteFolder, ID: 999}},
		{"toggleFavorite несуществующего", Request{Action: ActionToggleFavorite, ID: 999}},
		{"touch несуществующего", Request{Action: ActionTouch, ID: 999}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := applyErr(t, s, tc.req)
			// Все ошибки — на русском и не раскрывают секреты.
			if !hasCyrillic(err.Error()) {
				t.Errorf("сообщение не на русском: %v", err)
			}
			if strings.Contains(err.Error(), `C:\secrets`) || strings.Contains(err.Error(), "id_rsa") {
				t.Errorf("ошибка раскрывает путь к ключу: %v", err)
			}
		})
	}

	// Дубликат имени папки — дружелюбное сообщение вместо сырой ошибки SQLite.
	err := applyErr(t, s, Request{Action: ActionSaveFolder, Folder: Folder{Name: "prod"}})
	if !strings.Contains(err.Error(), "уже существует") {
		t.Fatalf("ожидалась ошибка уникальности имени папки, получено: %v", err)
	}

	// После всех ошибок данные не изменились.
	snap = apply(t, s, Request{Action: ActionList})
	if len(snap.Profiles) != 1 || len(snap.Folders) != 2 || findProfile(t, snap, id).ID != id {
		t.Fatalf("состояние изменилось после ошибок: %+v", snap)
	}
}

// hasCyrillic сообщает, содержит ли строка кириллицу.
func hasCyrillic(s string) bool {
	for _, r := range s {
		if r >= 0x0400 && r <= 0x04FF {
			return true
		}
	}
	return false
}

func TestSnapshotJSONNotEmptyArrays(t *testing.T) {
	s := open(t)
	snap := apply(t, s, Request{Action: ActionList})
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	got := string(data)
	if !strings.Contains(got, `"profiles":[]`) || !strings.Contains(got, `"folders":[]`) {
		t.Fatalf("пустые массивы кодируются как null: %s", got)
	}
	// Проверка camelCase-полей профиля.
	snap = apply(t, s, Request{Action: ActionSaveProfile, Profile: profile("a", "h")})
	data, _ = json.Marshal(snap)
	got = string(data)
	for _, key := range []string{`"keyPath"`, `"folderId"`, `"lastUsed"`, `"mfa"`, `"favorite"`, `"auth"`, `"host"`, `"port"`, `"user"`, `"name"`, `"id"`} {
		if !strings.Contains(got, key) {
			t.Fatalf("в JSON нет поля %s: %s", key, got)
		}
	}
}

func TestOpenCreatesDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "dir", "library.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	snap := apply(t, s, Request{Action: ActionList})
	if snap.Profiles == nil || snap.Folders == nil {
		t.Fatalf("база в созданном каталоге не работает")
	}
}
