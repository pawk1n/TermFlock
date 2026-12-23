// Package library сохраняет профили SSH-подключений и папки в локальной
// базе SQLite. Пароли и приватные ключи не хранятся: для аутентификации по
// ключу сохраняется только путь к файлу ключа. Цветовые метки окружений
// хранятся вместе с профилем или папкой; наследование метки от папки
// определяет клиент по FolderID и сырым полям снимка.
package library

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
	"termflock/internal/credentials"
	"termflock/internal/sshterm"
)

// Auth-методы аутентификации профиля.
const (
	AuthPassword    = "password"
	AuthKey         = "key"
	AuthAgent       = "agent"
	AuthInteractive = "interactive"
)

// Действия Request.Action.
const (
	ActionList           = "list"
	ActionSaveProfile    = "saveProfile"
	ActionSaveFolder     = "saveFolder"
	ActionDeleteProfile  = "deleteProfile"
	ActionDeleteFolder   = "deleteFolder"
	ActionToggleFavorite = "toggleFavorite"
	ActionTouch          = "touch"
)

// busyTimeout — таймаут ожидания разблокировки базы, миллисекунды.
const busyTimeout = 5000

// schemaVersion — версия схемы базы (PRAGMA user_version).
const schemaVersion = 1

// Profile — профиль SSH-подключения. FolderID 0 означает «без папки».
//
// Метка окружения: пустые Environment и EnvironmentColor означают, что своей
// метки нет, и профиль наследует метку папки (решает клиент по FolderID).
// EnvironmentDisabled — явно без метки, отменяет наследование; вместе с именем
// или цветом не сохраняется. Снимок отдаёт сохранённые значения как есть.
type Profile struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Auth     string `json:"auth"`
	KeyPath  string `json:"keyPath"`
	MFA      bool   `json:"mfa"`
	FolderID int64  `json:"folderId"`
	Favorite bool   `json:"favorite"`
	LastUsed int64  `json:"lastUsed"` // UnixMilli, клиентом не задаётся.

	Environment         string `json:"environment"`         // 1–16 кодовых точек после trim, "" — нет своей метки
	EnvironmentColor    string `json:"environmentColor"`    // #RRGGBB, "" — нет своей метки
	EnvironmentDisabled bool   `json:"environmentDisabled"` // явно без метки, отменяет наследование от папки

	Saved string `json:"saved,omitempty"` // scope only, never the secret or its reference
}

// Folder — папка для группировки профилей. Пустые Environment и
// EnvironmentColor означают «без метки».
type Folder struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`

	Environment      string `json:"environment"`      // 1–16 кодовых точек после trim
	EnvironmentColor string `json:"environmentColor"` // #RRGGBB
}

// Request — команда для Store.Apply.
type Request struct {
	Action   string       `json:"action"`
	Profile  Profile      `json:"profile"`
	Folder   Folder       `json:"folder"`
	ID       int64        `json:"id"`
	FolderID int64        `json:"folderId"`
	Change   SecretChange `json:"-"`
}

// Snapshot — полное состояние библиотеки. Срезы всегда не nil, чтобы при
// кодировании в JSON получались [] вместо null.
type Snapshot struct {
	Profiles []Profile `json:"profiles"`
	Folders  []Folder  `json:"folders"`
	SavedID  int64     `json:"savedId,omitempty"`
	Warning  string    `json:"warning,omitempty"`
}

// Store — хранилище. Один объект безопасен для конкурентного использования:
// все вызовы синхронизируются и выполняются через единственное соединение.
type Store struct {
	mu      sync.Mutex
	db      *sql.DB
	device  credentials.CredentialStore
	memory  *credentials.Memory
	session string
	warning string
}

// Open открывает (или создаёт) базу по полному пути path. Родительский каталог
// создаётся с правами 0700, если его ещё нет.
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("не указан путь к базе данных")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("не удалось создать каталог базы данных: %w", err)
		}
	}

	// busy_timeout задаётся через DSN, чтобы он действовал на любое
	// (пере)открытие единственного соединения.
	dsn := path + "?_pragma=busy_timeout(" + fmt.Sprint(busyTimeout) + ")"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть базу данных: %w", err)
	}
	db.SetMaxOpenConns(1)

	s := &Store{db: db, device: credentials.NewSystem(), memory: credentials.NewMemory(), session: rand.Text()}
	if err := s.migrate(); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	// Additive extension: 0.3.0 can still read the same profile database.
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS profile_secrets (
		profile_id INTEGER PRIMARY KEY, nonce TEXT NOT NULL, scope TEXT NOT NULL
	)`); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	// Цветовые метки окружений — такое же аддитивное расширение для базы 0.3.7.
	if err := s.ensureEnvironmentColumns(); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return s, nil
}

// Close закрывает базу данных.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	s.memory.Clear()
	return s.db.Close()
}

// Apply выполняет запрос и возвращает полный снимок состояния библиотеки.
// При ошибке возвращается пустой снимок.
func (s *Store) Apply(req Request) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.warning = ""
	if err := s.apply(&req); err != nil {
		return emptySnapshot(), err
	}
	snap, err := s.snapshot()
	snap.Warning = s.warning
	if err == nil && req.Action == ActionSaveProfile {
		snap.SavedID = req.Profile.ID
	}
	return snap, err
}

// apply выполняет действие без снятия снимка. Вызывается под s.mu.
func (s *Store) apply(req *Request) error {
	switch req.Action {
	case ActionList:
		return nil
	case ActionSaveProfile:
		return s.saveProfile(&req.Profile, req.Change)
	case "moveProfile":
		res, err := s.db.Exec(`UPDATE profiles SET folder_id = ? WHERE id = ?
			AND (? = 0 OR EXISTS(SELECT 1 FROM folders WHERE id = ?))`,
			req.FolderID, req.ID, req.FolderID, req.FolderID)
		if err != nil {
			return fmt.Errorf("не удалось переместить сервер: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return errors.New("сервер или папка не найдены")
		}
		return nil
	case ActionSaveFolder:
		return s.saveFolder(req.Folder)
	case ActionDeleteProfile:
		return s.deleteProfile(req.ID)
	case ActionDeleteFolder:
		return s.deleteFolder(req.ID)
	case ActionToggleFavorite:
		return s.toggleFavorite(req.ID)
	case ActionTouch:
		return s.touch(req.ID)
	default:
		return fmt.Errorf("неизвестное действие: %q", req.Action)
	}
}

// migrate создаёт схему при первом открытии и проверяет версию схемы.
func (s *Store) migrate() error {
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("не удалось прочитать версию схемы: %w", err)
	}
	switch version {
	case 0:
		tx, err := s.db.Begin()
		if err != nil {
			return fmt.Errorf("не удалось начать миграцию: %w", err)
		}
		defer tx.Rollback()
		for _, stmt := range []string{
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
		} {
			if _, err := tx.Exec(stmt); err != nil {
				return fmt.Errorf("не удалось создать схему: %w", err)
			}
		}
		if _, err := tx.Exec("PRAGMA user_version = " + fmt.Sprint(schemaVersion)); err != nil {
			return fmt.Errorf("не удалось записать версию схемы: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("не удалось завершить миграцию: %w", err)
		}
		return nil
	case schemaVersion:
		return nil
	default:
		return fmt.Errorf("неподдерживаемая версия схемы базы данных: %d", version)
	}
}

// ensureEnvironmentColumns добавляет колонки цветовых меток в базу, созданную ранней
// сборкой. Расширение аддитивное: user_version не меняется, у колонок есть
// умолчания, поэтому TermFlock 0.3.7 продолжает читать и писать ту же базу,
// не задевая метки. Вызывается при каждом открытии; повтор ничего не меняет.
func (s *Store) ensureEnvironmentColumns() error {
	for _, c := range []struct {
		table, name, ddl string
	}{
		{"profiles", "environment", `TEXT NOT NULL DEFAULT ''`},
		{"profiles", "environment_color", `TEXT NOT NULL DEFAULT ''`},
		{"profiles", "environment_disabled", `INTEGER NOT NULL DEFAULT 0`},
		{"folders", "environment", `TEXT NOT NULL DEFAULT ''`},
		{"folders", "environment_color", `TEXT NOT NULL DEFAULT ''`},
	} {
		present, err := s.hasColumn(c.table, c.name)
		if err != nil {
			return fmt.Errorf("не удалось проверить схему базы данных: %w", err)
		}
		if present {
			continue
		}
		_, err = s.db.Exec("ALTER TABLE " + c.table + " ADD COLUMN " + c.name + " " + c.ddl)
		if err != nil {
			// Второй экземпляр мог успеть добавить колонку. Проверяем результат,
			// не полагаясь на текст ошибки конкретного драйвера SQLite.
			if added, checkErr := s.hasColumn(c.table, c.name); checkErr != nil || !added {
				return fmt.Errorf("не удалось расширить схему базы данных: %w", errors.Join(err, checkErr))
			}
		}
	}
	return nil
}

func (s *Store) hasColumn(table, name string) (bool, error) {
	var present bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name = ?)`,
		table, name).Scan(&present)
	return present, err
}

// snapshot загружает полное состояние. Вызывается под s.mu.
func (s *Store) snapshot() (Snapshot, error) {
	profiles, err := s.loadProfiles()
	if err != nil {
		return emptySnapshot(), err
	}
	folders, err := s.loadFolders()
	if err != nil {
		return emptySnapshot(), err
	}
	sortByName(profiles, func(p Profile) string { return p.Name })
	sortByName(folders, func(f Folder) string { return f.Name })
	return Snapshot{Profiles: profiles, Folders: folders}, nil
}

// loadProfiles загружает все профили. Вызывается под s.mu.
func (s *Store) loadProfiles() ([]Profile, error) {
	rows, err := s.db.Query(`
		SELECT id, name, host, port, user, auth, key_path, mfa, folder_id, favorite, last_used,
		       environment, environment_color, environment_disabled,
		       CASE scope WHEN 'device' THEN 'device' WHEN ? THEN 'session' ELSE '' END
		FROM profiles LEFT JOIN profile_secrets ON profile_id = id`, s.session)
	if err != nil {
		return nil, fmt.Errorf("не удалось загрузить профили: %w", err)
	}
	defer rows.Close()

	profiles := []Profile{}
	for rows.Next() {
		var p Profile
		var mfa, favorite, disabled int
		if err := rows.Scan(&p.ID, &p.Name, &p.Host, &p.Port, &p.User, &p.Auth,
			&p.KeyPath, &mfa, &p.FolderID, &favorite, &p.LastUsed,
			&p.Environment, &p.EnvironmentColor, &disabled, &p.Saved); err != nil {
			return nil, fmt.Errorf("не удалось загрузить профили: %w", err)
		}
		p.MFA = mfa != 0
		p.Favorite = favorite != 0
		p.EnvironmentDisabled = disabled != 0
		profiles = append(profiles, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("не удалось загрузить профили: %w", err)
	}
	return profiles, nil
}

// loadFolders загружает все папки. Вызывается под s.mu.
func (s *Store) loadFolders() ([]Folder, error) {
	rows, err := s.db.Query(`SELECT id, name, environment, environment_color FROM folders`)
	if err != nil {
		return nil, fmt.Errorf("не удалось загрузить папки: %w", err)
	}
	defer rows.Close()

	folders := []Folder{}
	for rows.Next() {
		var f Folder
		if err := rows.Scan(&f.ID, &f.Name, &f.Environment, &f.EnvironmentColor); err != nil {
			return nil, fmt.Errorf("не удалось загрузить папки: %w", err)
		}
		folders = append(folders, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("не удалось загрузить папки: %w", err)
	}
	return folders, nil
}

// sortByName сортирует срез по имени без учёта регистра.
func sortByName[T any](items []T, name func(T) string) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := strings.ToLower(name(items[i])), strings.ToLower(name(items[j]))
		if a == b {
			return name(items[i]) < name(items[j])
		}
		return a < b
	})
}

func emptySnapshot() Snapshot {
	return Snapshot{Profiles: []Profile{}, Folders: []Folder{}}
}

// saveProfile создаёт профиль (ID 0) или обновляет существующий. lastUsed
// всегда берётся из базы (у нового профиля — 0). Вызывается под s.mu.
func (s *Store) saveProfile(p *Profile, change SecretChange) error {
	p.Name = strings.TrimSpace(p.Name)
	p.Host = strings.TrimSpace(p.Host)
	p.User = strings.TrimSpace(p.User)
	p.KeyPath = strings.TrimSpace(p.KeyPath)
	if p.Name == "" {
		return fmt.Errorf("укажите имя профиля")
	}
	if err := sshterm.ValidateTarget(p.Host, p.User); err != nil {
		return err
	}
	if p.Port <= 0 || p.Port > 65535 {
		return fmt.Errorf("порт должен быть от 1 до 65535")
	}
	switch p.Auth {
	case AuthKey:
		if p.KeyPath == "" {
			return fmt.Errorf("для аутентификации по ключу укажите путь к файлу ключа")
		}
	case AuthPassword, AuthAgent, AuthInteractive:
		if p.KeyPath != "" {
			return fmt.Errorf("путь к ключу допустим только при аутентификации по ключу")
		}
	default:
		return errors.New("неизвестный метод аутентификации")
	}
	environment, color, err := checkLabel(p.Environment, p.EnvironmentColor)
	if err != nil {
		return err
	}
	if p.EnvironmentDisabled && environment != "" {
		return errors.New("у сервера без метки окружения не может быть имени или цвета окружения")
	}
	p.Environment, p.EnvironmentColor = environment, color
	// A second instance may delete the folder while the editor is open.
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("не удалось начать сохранение профиля: %w", err)
	}
	defer tx.Rollback()
	if p.FolderID != 0 {
		var exists int
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM folders WHERE id = ?)`, p.FolderID).Scan(&exists)
		if err != nil {
			return fmt.Errorf("не удалось проверить папку: %w", err)
		}
		if exists == 0 {
			return fmt.Errorf("указанная папка не найдена")
		}
	}

	if p.ID == 0 {
		res, err := tx.Exec(`
			INSERT INTO profiles (name, host, port, user, auth, key_path, mfa, folder_id, favorite, last_used,
				environment, environment_color, environment_disabled)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)`,
			p.Name, p.Host, p.Port, p.User, p.Auth, p.KeyPath, b2i(p.MFA), p.FolderID, b2i(p.Favorite),
			p.Environment, p.EnvironmentColor, b2i(p.EnvironmentDisabled))
		if err != nil {
			return fmt.Errorf("не удалось сохранить профиль: %w", err)
		}
		p.ID, err = res.LastInsertId()
		if err != nil {
			return fmt.Errorf("не удалось получить номер профиля: %w", err)
		}
		return s.commitSecret(tx, *p, reference{}, change)
	}

	old, err := readRef(tx, p.ID)
	if err != nil {
		return err
	}
	res, err := tx.Exec(`
		UPDATE profiles SET
			name = ?, host = ?, port = ?, user = ?, auth = ?, key_path = ?,
			mfa = ?, folder_id = ?, favorite = ?,
			environment = ?, environment_color = ?, environment_disabled = ?
		WHERE id = ?`,
		p.Name, p.Host, p.Port, p.User, p.Auth, p.KeyPath, b2i(p.MFA), p.FolderID, b2i(p.Favorite),
		p.Environment, p.EnvironmentColor, b2i(p.EnvironmentDisabled), p.ID)
	if err != nil {
		return fmt.Errorf("не удалось сохранить профиль: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("профиль не найден")
	}
	return s.commitSecret(tx, *p, old, change)
}

// saveFolder создаёт папку (ID 0) или переименовывает существующую. Имена
// папок уникальны. Вызывается под s.mu.
func (s *Store) saveFolder(f Folder) error {
	f.Name = strings.TrimSpace(f.Name)
	if f.Name == "" {
		return fmt.Errorf("укажите имя папки")
	}
	environment, color, err := checkLabel(f.Environment, f.EnvironmentColor)
	if err != nil {
		return err
	}
	f.Environment, f.EnvironmentColor = environment, color

	if f.ID == 0 {
		_, err := s.db.Exec(`INSERT INTO folders (name, environment, environment_color) VALUES (?, ?, ?)`,
			f.Name, f.Environment, f.EnvironmentColor)
		if err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("папка с таким именем уже существует")
			}
			return fmt.Errorf("не удалось сохранить папку: %w", err)
		}
		return nil
	}

	res, err := s.db.Exec(`UPDATE folders SET name = ?, environment = ?, environment_color = ? WHERE id = ?`,
		f.Name, f.Environment, f.EnvironmentColor, f.ID)
	if err != nil {
		if isUniqueViolation(err) {
			return fmt.Errorf("папка с таким именем уже существует")
		}
		return fmt.Errorf("не удалось сохранить папку: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("папка не найдена")
	}
	return nil
}

// deleteFolder удаляет папку, предварительно перенося её профили в корень.
// Вызывается под s.mu.
func (s *Store) deleteFolder(id int64) error {
	if id == 0 {
		return fmt.Errorf("папка не найдена")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("не удалось удалить папку: %w", err)
	}
	defer tx.Rollback()

	res, err := tx.Exec(`DELETE FROM folders WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("не удалось удалить папку: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("папка не найдена")
	}
	if _, err := tx.Exec(`UPDATE profiles SET folder_id = 0 WHERE folder_id = ?`, id); err != nil {
		return fmt.Errorf("не удалось удалить папку: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("не удалось удалить папку: %w", err)
	}
	return nil
}

func (s *Store) deleteProfile(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old, err := readRef(tx, id)
	if err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM profiles WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("не удалось удалить профиль: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("профиль не найден")
	}
	return s.commitSecret(tx, Profile{ID: id}, old, SecretChange{Scope: "forget"})
}

// toggleFavorite переключает избранное у профиля. Вызывается под s.mu.
func (s *Store) toggleFavorite(id int64) error {
	res, err := s.db.Exec(`UPDATE profiles SET favorite = 1 - favorite WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("не удалось изменить избранное: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("профиль не найден")
	}
	return nil
}

// touch обновляет lastUsed профиля текущим временем (UnixMilli).
// Вызывается под s.mu.
func (s *Store) touch(id int64) error {
	res, err := s.db.Exec(`UPDATE profiles SET last_used = ? WHERE id = ?`,
		time.Now().UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("не удалось обновить время использования: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("профиль не найден")
	}
	return nil
}

// b2i кодирует bool как 0/1 для SQLite.
func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// isUniqueViolation распознаёт нарушение уникальности (SQLite/modernc).
func isUniqueViolation(err error) bool {
	var serr *sqlite.Error
	if errors.As(err, &serr) && serr.Code() == 2067 { // SQLITE_CONSTRAINT_UNIQUE
		return true
	}
	// Запасной вариант на случай другого формата ошибки драйвера.
	return strings.Contains(err.Error(), "UNIQUE constraint failed")
}
