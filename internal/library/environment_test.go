package library

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"termflock/internal/credentials"
	"termflock/internal/sshterm"
)

func findFolder(t *testing.T, snap Snapshot, id int64) Folder {
	t.Helper()
	for _, f := range snap.Folders {
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("папка %d не найдена в снимке: %+v", id, snap.Folders)
	return Folder{}
}

func userVersion(t *testing.T, db *sql.DB) int {
	t.Helper()
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatalf("PRAGMA user_version: %v", err)
	}
	return version
}

func TestEnvironmentLabels(t *testing.T) {
	s := open(t)

	// Метка папки сохраняется после trim.
	fSnap := apply(t, s, Request{Action: ActionSaveFolder, Folder: Folder{
		Name: "prod", Environment: "  PROD  ", EnvironmentColor: " #E5484D ",
	}})
	folder := fSnap.Folders[0]
	if folder.Environment != "PROD" || folder.EnvironmentColor != "#E5484D" {
		t.Fatalf("метка папки не сохранена или не обрезана: %+v", folder)
	}

	// Без своих полей профиль наследует папку: снимок отдаёт пустые сырые поля,
	// а не метку папки.
	p := profile("router", "10.0.0.1")
	p.FolderID = folder.ID
	snap := apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	p = findProfile(t, snap, snap.SavedID)
	if p.Environment != "" || p.EnvironmentColor != "" || p.EnvironmentDisabled {
		t.Fatalf("профиль без метки должен остаться без своих полей: %+v", p)
	}

	// Своя метка.
	p.Environment, p.EnvironmentColor = "STAGE", "#00B5D8"
	snap = apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	if got := findProfile(t, snap, p.ID); got.Environment != "STAGE" || got.EnvironmentColor != "#00B5D8" {
		t.Fatalf("своя метка профиля не сохранена: %+v", got)
	}

	// Явно без метки: флаг отменяет наследование, имя и цвет пустые.
	p.Environment, p.EnvironmentColor, p.EnvironmentDisabled = "", "", true
	snap = apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	if got := findProfile(t, snap, p.ID); !got.EnvironmentDisabled || got.Environment != "" || got.EnvironmentColor != "" {
		t.Fatalf("явное отключение метки не сохранено: %+v", got)
	}

	// Очистка возвращает наследование.
	p.EnvironmentDisabled = false
	snap = apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	if got := findProfile(t, snap, p.ID); got.EnvironmentDisabled || got.Environment != "" || got.EnvironmentColor != "" {
		t.Fatalf("флаг метки не сброшен: %+v", got)
	}

	// Снятие метки папки.
	snap = apply(t, s, Request{Action: ActionSaveFolder, Folder: Folder{ID: folder.ID, Name: "prod"}})
	if got := snap.Folders[0]; got.Environment != "" || got.EnvironmentColor != "" {
		t.Fatalf("метка папки не сброшена: %+v", got)
	}
}

func TestEnvironmentJSON(t *testing.T) {
	s := open(t)

	// Новый клиент присылает метку папки в JSON.
	var req Request
	body := `{"action":"saveFolder","folder":{"id":0,"name":"prod","environment":"PROD","environmentColor":"#e5484d"}}`
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	snap := apply(t, s, req)
	if f := snap.Folders[0]; f.Environment != "PROD" || f.EnvironmentColor != "#e5484d" {
		t.Fatalf("метка папки из JSON: %+v", f)
	}

	// Старый клиент не присылает полей метки: профиль без своей метки.
	body = `{"action":"saveProfile","profile":{"id":0,"name":"router","host":"10.0.0.1",` +
		`"port":22,"user":"root","auth":"password"}}`
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	snap = apply(t, s, req)
	p := findProfile(t, snap, snap.SavedID)
	if p.Environment != "" || p.EnvironmentColor != "" || p.EnvironmentDisabled {
		t.Fatalf("старый клиент без полей метки получил метку: %+v", p)
	}

	// Снимок всегда содержит сырые поля метки с теми же именами.
	p.EnvironmentDisabled = true
	snap = apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Profiles []map[string]any `json:"profiles"`
		Folders  []map[string]any `json:"folders"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	if f := out.Folders[0]; f["environment"] != "PROD" || f["environmentColor"] != "#e5484d" {
		t.Fatalf("JSON папки: %v", f)
	}
	if _, ok := out.Folders[0]["environmentDisabled"]; ok {
		t.Fatalf("у папки не должно быть поля environmentDisabled: %v", out.Folders[0])
	}
	if pj := out.Profiles[0]; pj["environment"] != "" || pj["environmentColor"] != "" || pj["environmentDisabled"] != true {
		t.Fatalf("JSON профиля: %v", pj)
	}
}

func TestEnvironmentBoundaries(t *testing.T) {
	s := open(t)
	snap := apply(t, s, Request{Action: ActionSaveProfile, Profile: profile("router", "10.0.0.1")})
	id := snap.Profiles[0].ID

	cases := []struct {
		name, environment, color string
	}{
		{"16 ASCII", strings.Repeat("P", 16), "#FF0000"},
		{"16 кириллических", strings.Repeat("П", 16), "#ff0000"},
		{"16 emoji", strings.Repeat("🟢", 16), "#Ff0000"},
		{"16 с combining", strings.Repeat("е\u0301", 8), "#000000"},
		{"пробел внутри", "Pre prod", "#000000"},
		{"trim", "  DEV\t", "#000000"},
		{"нижний регистр сохраняется", "dev", "#e5484d"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := profile("router", "10.0.0.1")
			p.ID, p.Environment, p.EnvironmentColor = id, tc.environment, tc.color
			snap := apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
			got := findProfile(t, snap, id)
			if got.Environment != strings.TrimSpace(tc.environment) || got.EnvironmentColor != tc.color {
				t.Fatalf("метка: %+v, ожидались %q и %q", got, strings.TrimSpace(tc.environment), tc.color)
			}
		})
	}
}

func TestEnvironmentValidation(t *testing.T) {
	s := open(t)
	snap := apply(t, s, Request{Action: ActionSaveProfile, Profile: profile("router", "10.0.0.1")})
	id := snap.Profiles[0].ID
	folderID := apply(t, s, Request{Action: ActionSaveFolder, Folder: Folder{Name: "prod"}}).Folders[0].ID

	cases := []struct {
		name        string
		environment string
		color       string
		disabled    bool
		profileOnly bool // у папки нет флага «без метки»
	}{
		{"цвет без имени", "", "#FF0000", false, false},
		{"имя без цвета", "PROD", "", false, false},
		{"имя из пробелов", "   ", "#FF0000", false, false},
		{"цвет из пробелов", "PROD", " ", false, false},
		{"17 символов", strings.Repeat("P", 17), "#FF0000", false, false},
		{"17 кириллических", strings.Repeat("П", 17), "#FF0000", false, false},
		{"17 emoji", strings.Repeat("🟢", 17), "#FF0000", false, false},
		{"18 кодовых точек", strings.Repeat("е\u0301", 9), "#FF0000", false, false},
		{"перевод строки", "PR\nOD", "#FF0000", false, false},
		{"табуляция", "PRO\tD", "#FF0000", false, false},
		{"NUL", "PRO\x00D", "#FF0000", false, false},
		{"DEL", "PRO\x7fD", "#FF0000", false, false},
		{"NEL", "PRO\u0085D", "#FF0000", false, false},
		{"U+009F", "PRO\u009fD", "#FF0000", false, false},
		{"ALM", "PROD\u061c", "#FF0000", false, false},
		{"LRM", "\u200ePROD", "#FF0000", false, false},
		{"RLM", "PROD\u200f", "#FF0000", false, false},
		{"LRE", "\u202aPROD", "#FF0000", false, false},
		{"RLO", "\u202eDORP", "#FF0000", false, false},
		{"PDF", "PROD\u202c", "#FF0000", false, false},
		{"LRO", "\u202dPROD", "#FF0000", false, false},
		{"RLI", "\u2067PROD", "#FF0000", false, false},
		{"PDI", "PROD\u2069", "#FF0000", false, false},
		{"ZWSP", "PROD\u200b", "#FF0000", false, false},
		{"ZWJ", "PRO\u200dD", "#FF0000", false, false},
		{"BOM", "\ufeffPROD", "#FF0000", false, false},
		{"разделитель строк", "PRO\u2028D", "#FF0000", false, false},
		{"разделитель абзацев", "PRO\u2029D", "#FF0000", false, false},
		{"невалидный UTF-8", "PRO\xffD", "#FF0000", false, false},
		{"цвет без #", "PROD", "FF0000", false, false},
		{"цвет из 3 hex", "PROD", "#F00", false, false},
		{"цвет из 8 hex", "PROD", "#FF0000AA", false, false},
		{"цвет не hex", "PROD", "#GGGGGG", false, false},
		{"цвет rgb()", "PROD", "rgb(255,0,0)", false, false},
		{"цвет с пробелом внутри", "PROD", "#FF 000", false, false},
		{"цвет с не-ASCII hex", "PROD", "#FFОООО", false, false},
		{"без метки и с именем", "PROD", "#FF0000", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := profile("router", "10.0.0.1")
			p.ID, p.Environment, p.EnvironmentColor, p.EnvironmentDisabled = id, tc.environment, tc.color, tc.disabled
			if err := applyErr(t, s, Request{Action: ActionSaveProfile, Profile: p}); !hasCyrillic(err.Error()) {
				t.Errorf("сообщение не на русском: %v", err)
			}
			if tc.profileOnly {
				return
			}
			f := Folder{ID: folderID, Name: "prod", Environment: tc.environment, EnvironmentColor: tc.color}
			if err := applyErr(t, s, Request{Action: ActionSaveFolder, Folder: f}); !hasCyrillic(err.Error()) {
				t.Errorf("сообщение не на русском: %v", err)
			}
		})
	}

	// Создание с некорректной меткой тоже отклоняется.
	p := profile("bad", "10.0.0.9")
	p.Environment, p.EnvironmentColor = "PROD", "red"
	applyErr(t, s, Request{Action: ActionSaveProfile, Profile: p})
	applyErr(t, s, Request{Action: ActionSaveFolder, Folder: Folder{Name: "stage", Environment: "STAGE"}})

	// После всех ошибок данные не изменились.
	snap = apply(t, s, Request{Action: ActionList})
	if len(snap.Profiles) != 1 || len(snap.Folders) != 1 {
		t.Fatalf("состояние изменилось после ошибок: %+v", snap)
	}
	if got := findProfile(t, snap, id); got.Environment != "" || got.EnvironmentColor != "" || got.EnvironmentDisabled {
		t.Fatalf("некорректная метка сохранена: %+v", got)
	}
	if got := snap.Folders[0]; got.Environment != "" || got.EnvironmentColor != "" {
		t.Fatalf("некорректная метка папки сохранена: %+v", got)
	}
}

func TestEnvironmentPersistsOnReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	folder := apply(t, s, Request{Action: ActionSaveFolder, Folder: Folder{
		Name: "prod", Environment: "PROD", EnvironmentColor: "#E5484D",
	}}).Folders[0]
	p := profile("router", "10.0.0.1")
	p.FolderID, p.Environment, p.EnvironmentColor = folder.ID, "STAGE", "#00B5D8"
	snap := apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	id := snap.Profiles[0].ID
	off := profile("backup", "10.0.0.2")
	off.FolderID, off.EnvironmentDisabled = folder.ID, true
	offID := apply(t, s, Request{Action: ActionSaveProfile, Profile: off}).SavedID
	apply(t, s, Request{Action: ActionToggleFavorite, ID: id})
	apply(t, s, Request{Action: ActionTouch, ID: id})
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Повторное открытие новой базы: расширение ничего не меняет.
	s, err = Open(path)
	if err != nil {
		t.Fatalf("повторное Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	if v := userVersion(t, s.db); v != schemaVersion {
		t.Fatalf("user_version = %d, ожидалась %d", v, schemaVersion)
	}
	snap = apply(t, s, Request{Action: ActionList})
	if got := findProfile(t, snap, id); got.FolderID != folder.ID || !got.Favorite || got.LastUsed == 0 ||
		got.Environment != "STAGE" || got.EnvironmentColor != "#00B5D8" || got.EnvironmentDisabled {
		t.Fatalf("профиль потерян после переоткрытия: %+v", got)
	}
	if got := findProfile(t, snap, offID); !got.EnvironmentDisabled || got.Environment != "" || got.EnvironmentColor != "" {
		t.Fatalf("флаг «без метки» потерян после переоткрытия: %+v", got)
	}
	if got := findFolder(t, snap, folder.ID); got.Environment != "PROD" || got.EnvironmentColor != "#E5484D" {
		t.Fatalf("метка папки потеряна после переоткрытия: %+v", got)
	}
}

func TestEnvironmentEditKeepsSecret(t *testing.T) {
	s := open(t)
	vault := credentials.NewMemory()
	s.device = vault
	cfg := sshterm.Config{Host: "test.local", Port: 22, User: "qa", Auth: AuthPassword}
	secret := rand.Text()
	id, _, err := s.Remember(0, cfg, SecretChange{Scope: "device", Value: secret})
	if err != nil {
		t.Fatal(err)
	}
	apply(t, s, Request{Action: ActionToggleFavorite, ID: id})
	apply(t, s, Request{Action: ActionTouch, ID: id})
	lookup := func() {
		t.Helper()
		if value, err := s.Lookup(id, cfg); err != nil || value != secret {
			t.Fatalf("привязка пароля потеряна после правки метки: %v", err)
		}
	}

	// Метка не входит в сравнение параметров входа: правка только метки
	// сохраняет пароль, избранное и lastUsed.
	snap := apply(t, s, Request{Action: ActionList})
	p := findProfile(t, snap, id)
	p.Environment, p.EnvironmentColor = "PROD", "#E5484D"
	snap = apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	p = findProfile(t, snap, id)
	if !p.Favorite || p.LastUsed == 0 || p.Environment != "PROD" {
		t.Fatalf("правка метки затронула другие поля: %+v", p)
	}
	lookup()

	// Отключение, повторное сохранение без изменений и переименование.
	p.Environment, p.EnvironmentColor, p.EnvironmentDisabled = "", "", true
	p = findProfile(t, apply(t, s, Request{Action: ActionSaveProfile, Profile: p}), id)
	p = findProfile(t, apply(t, s, Request{Action: ActionSaveProfile, Profile: p}), id)
	if !p.EnvironmentDisabled {
		t.Fatalf("повторное сохранение сбросило флаг: %+v", p)
	}
	lookup()
	p.Name = "renamed"
	if got := findProfile(t, apply(t, s, Request{Action: ActionSaveProfile, Profile: p}), id); got.Name != "renamed" ||
		!got.EnvironmentDisabled || got.Saved != "device" {
		t.Fatalf("переименование: %+v", got)
	}
	lookup()

	// Смена адреса по-прежнему сбрасывает привязку.
	p = findProfile(t, apply(t, s, Request{Action: ActionList}), id)
	p.Host = "other.local"
	apply(t, s, Request{Action: ActionSaveProfile, Profile: p})
	if _, err := s.Lookup(id, cfg); err == nil {
		t.Fatal("пароль пережил смену адреса")
	}
}

func TestEnvironmentMoveAndDelete(t *testing.T) {
	s := open(t)
	newFolder := func(name, environment, color string) Folder {
		t.Helper()
		snap := apply(t, s, Request{Action: ActionSaveFolder, Folder: Folder{
			Name: name, Environment: environment, EnvironmentColor: color,
		}})
		for _, f := range snap.Folders {
			if f.Name == name {
				return f
			}
		}
		t.Fatalf("папка %q не найдена в снимке: %+v", name, snap.Folders)
		return Folder{}
	}
	prod, stage := newFolder("prod", "PROD", "#E5484D"), newFolder("stage", "STAGE", "#00B5D8")
	p := profile("router", "10.0.0.1")
	p.FolderID, p.EnvironmentDisabled = prod.ID, true
	id := apply(t, s, Request{Action: ActionSaveProfile, Profile: p}).Profiles[0].ID

	// Перемещение меняет только папку: свои поля метки остаются сырыми,
	// наследование от новой папки решает клиент.
	snap := apply(t, s, Request{Action: "moveProfile", ID: id, FolderID: stage.ID})
	if got := findProfile(t, snap, id); got.FolderID != stage.ID || !got.EnvironmentDisabled ||
		got.Environment != "" || got.EnvironmentColor != "" {
		t.Fatalf("moveProfile: %+v", got)
	}
	snap = apply(t, s, Request{Action: "moveProfile", ID: id, FolderID: 0})
	if got := findProfile(t, snap, id); got.FolderID != 0 || !got.EnvironmentDisabled {
		t.Fatalf("moveProfile в корень: %+v", got)
	}

	// Метка папки переживает удаление другой папки и самих профилей.
	snap = apply(t, s, Request{Action: ActionDeleteProfile, ID: id})
	if len(snap.Profiles) != 0 {
		t.Fatalf("deleteProfile: %+v", snap.Profiles)
	}
	snap = apply(t, s, Request{Action: ActionDeleteFolder, ID: stage.ID})
	if got := findFolder(t, snap, prod.ID); got.Name != "prod" || got.Environment != "PROD" || got.EnvironmentColor != "#E5484D" {
		t.Fatalf("deleteFolder задел метку соседней папки: %+v", got)
	}
	if len(snap.Folders) != 1 {
		t.Fatalf("deleteFolder: %+v", snap.Folders)
	}
}

// legacySchema — схема TermFlock 0.3.7, до цветовых меток.
var legacySchema = []string{
	`CREATE TABLE profiles (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT    NOT NULL,
		host       TEXT    NOT NULL,
		port       INTEGER NOT NULL,
		user       TEXT    NOT NULL,
		auth       TEXT    NOT NULL,
		key_path   TEXT    NOT NULL DEFAULT '',
		mfa        INTEGER NOT NULL DEFAULT 0,
		folder_id  INTEGER NOT NULL DEFAULT 0,
		favorite   INTEGER NOT NULL DEFAULT 0,
		last_used  INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE folders (
		id   INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE
	)`,
	`CREATE TABLE profile_secrets (
		profile_id INTEGER PRIMARY KEY, nonce TEXT NOT NULL, scope TEXT NOT NULL
	)`,
	`PRAGMA user_version = 1`,
}

// legacyOpen открывает базу напрямую, минуя Store, как это делала сборка 0.3.7.
func legacyOpen(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	db.SetMaxOpenConns(1)
	return db
}

func legacyExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("запрос 0.3.7 %q: %v", query, err)
	}
}

func TestLegacyDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	const lastUsed = 1700000000123
	secret := rand.Text()

	// База 0.3.7: папка, профиль с избранным и привязкой пароля, версия схемы 1.
	vault := credentials.NewMemory()
	cfg := sshterm.Config{Host: "legacy.local", Port: 22, User: "qa", Auth: AuthPassword}
	ref := reference{target: target(connectionProfile(1, cfg)), nonce: "legacy-nonce", scope: "device"}
	if err := vault.Put(ref.key(), []byte(secret)); err != nil {
		t.Fatal(err)
	}
	db := legacyOpen(t, path)
	for _, stmt := range legacySchema {
		legacyExec(t, db, stmt)
	}
	legacyExec(t, db, `INSERT INTO folders (name) VALUES ('prod')`)
	legacyExec(t, db, `INSERT INTO profiles (name, host, port, user, auth, key_path, mfa, folder_id, favorite, last_used)
		VALUES ('router', 'legacy.local', 22, 'qa', 'password', '', 1, 1, 1, ?)`, lastUsed)
	legacyExec(t, db, `INSERT INTO profile_secrets (profile_id, nonce, scope) VALUES (1, 'legacy-nonce', 'device')`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Новая сборка открывает старую базу: данные на месте, меток нет, версия не поднята.
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open базы 0.3.7: %v", err)
	}
	s.device = vault
	snap := apply(t, s, Request{Action: ActionList})
	got := findProfile(t, snap, 1)
	if got.Name != "router" || got.Host != cfg.Host || got.Port != cfg.Port || got.User != cfg.User || got.Auth != cfg.Auth ||
		!got.MFA || got.FolderID != 1 || !got.Favorite || got.LastUsed != lastUsed || got.Saved != "device" {
		t.Fatalf("профиль 0.3.7 повреждён: %+v", got)
	}
	if got.Environment != "" || got.EnvironmentColor != "" || got.EnvironmentDisabled {
		t.Fatalf("у старого профиля появилась метка: %+v", got)
	}
	if f := snap.Folders[0]; f.ID != 1 || f.Name != "prod" || f.Environment != "" || f.EnvironmentColor != "" {
		t.Fatalf("папка 0.3.7 повреждена: %+v", f)
	}
	// Сборка 0.3.7 принимает только версию 1: расширение не поднимает user_version.
	if v := userVersion(t, s.db); v != 1 {
		t.Fatalf("user_version = %d, сборка 0.3.7 не откроет базу", v)
	}
	if value, err := s.Lookup(1, cfg); err != nil || value != secret {
		t.Fatalf("привязка пароля не пережила расширение схемы: %v", err)
	}

	// Метки записываются в старую базу.
	apply(t, s, Request{Action: ActionSaveFolder, Folder: Folder{
		ID: 1, Name: "prod", Environment: "PROD", EnvironmentColor: "#E5484D",
	}})
	got.Environment, got.EnvironmentColor = "STAGE", "#00B5D8"
	apply(t, s, Request{Action: ActionSaveProfile, Profile: got})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Сборка 0.3.7 продолжает работать с той же базой своими запросами:
	// читает явным списком колонок, правит и добавляет профили, переименовывает папку.
	db = legacyOpen(t, path)
	if v := userVersion(t, db); v != 1 {
		t.Fatalf("user_version = %d, сборка 0.3.7 открыла бы базу с ошибкой", v)
	}
	rows, err := db.Query(`SELECT id, name, host, port, user, auth, key_path, mfa, folder_id, favorite, last_used,
		CASE scope WHEN 'device' THEN 'device' WHEN ? THEN 'session' ELSE '' END
		FROM profiles LEFT JOIN profile_secrets ON profile_id = id`, "other-session")
	if err != nil {
		t.Fatal(err)
	}
	var legacy int
	for rows.Next() {
		legacy++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil || legacy != 1 {
		t.Fatalf("чтение 0.3.7: %d строк, %v", legacy, err)
	}
	legacyExec(t, db, `UPDATE profiles SET
		name = ?, host = ?, port = ?, user = ?, auth = ?, key_path = ?, mfa = ?, folder_id = ?, favorite = ?
		WHERE id = ?`, "router-2", "legacy.local", 22, "qa", "password", "", 1, 0, 1, 1)
	legacyExec(t, db, `INSERT INTO profiles (name, host, port, user, auth, key_path, mfa, folder_id, favorite, last_used)
		VALUES ('added', 'h', 22, 'root', 'agent', '', 0, 1, 0, 0)`)
	legacyExec(t, db, `UPDATE folders SET name = ? WHERE id = ?`, "production", 1)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Новая сборка видит правки 0.3.7 и свои метки: сборка 0.3.7 их не задела.
	s, err = Open(path)
	if err != nil {
		t.Fatalf("Open после записи 0.3.7: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	s.device = vault
	snap = apply(t, s, Request{Action: ActionList})
	if len(snap.Profiles) != 2 || len(snap.Folders) != 1 {
		t.Fatalf("данные после записи 0.3.7: %+v", snap)
	}
	got = findProfile(t, snap, 1)
	if got.Name != "router-2" || got.FolderID != 0 || !got.MFA || !got.Favorite || got.LastUsed != lastUsed ||
		got.Environment != "STAGE" || got.EnvironmentColor != "#00B5D8" || got.EnvironmentDisabled {
		t.Fatalf("профиль после записи 0.3.7: %+v", got)
	}
	if added := findProfile(t, snap, 2); added.Name != "added" || added.FolderID != 1 ||
		added.Environment != "" || added.EnvironmentColor != "" || added.EnvironmentDisabled {
		t.Fatalf("профиль, добавленный сборкой 0.3.7: %+v", added)
	}
	if f := snap.Folders[0]; f.Name != "production" || f.Environment != "PROD" || f.EnvironmentColor != "#E5484D" {
		t.Fatalf("папка после переименования 0.3.7: %+v", f)
	}
	if v := userVersion(t, s.db); v != 1 {
		t.Fatalf("user_version = %d после перезаписи, ожидалась 1", v)
	}
	if value, err := s.Lookup(1, cfg); err != nil || value != secret {
		t.Fatalf("привязка пароля не пережила запись 0.3.7: %v", err)
	}
}

func TestLegacyDatabaseConcurrentOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	db := legacyOpen(t, path)
	for _, stmt := range legacySchema {
		legacyExec(t, db, stmt)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Несколько экземпляров открывают старую базу одновременно: расширение
	// проходит один раз, остальные не падают на существующих колонках.
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := Open(path)
			if err == nil {
				err = s.Close()
			}
			if err != nil {
				results <- err
			}
		}()
	}
	wg.Wait()
	close(results)
	for err := range results {
		t.Error(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	snap := apply(t, s, Request{Action: ActionSaveFolder, Folder: Folder{
		Name: "prod", Environment: "PROD", EnvironmentColor: "#E5484D",
	}})
	if f := snap.Folders[0]; f.Environment != "PROD" || f.EnvironmentColor != "#E5484D" {
		t.Fatalf("после одновременного открытия метка не сохраняется: %+v", f)
	}
}
