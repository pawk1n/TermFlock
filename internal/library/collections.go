package library

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"unicode/utf8"
)

// Локальные записи интерфейса — шаблоны команд, сохранённые раскладки и
// закладки каталогов SFTP — лежат в той же базе, что и профили, но в отдельных
// аддитивных таблицах. Apply и Snapshot их не видят: доступ идёт только через
// Store.Collections по фиксированному JSON-контракту (CollectionRequest,
// CollectionResult). Сообщения об ошибках не повторяют присланные значения.

// Виды записей CollectionRequest.Kind. Вид выбирает таблицу в коде; имя
// таблицы никогда не приходит из запроса.
const (
	KindCommands  = "commands"
	KindLayouts   = "layouts"
	KindBookmarks = "bookmarks"
)

// Действия CollectionRequest.Action; для списка используется ActionList.
const (
	ActionSave   = "save"
	ActionDelete = "delete"
)

// Вид узла раскладки и направление разделения.
const (
	TreePane  = "pane"
	TreeSplit = "split"

	DirectionRight = "right"
	DirectionDown  = "down"
)

// Лимиты локальных записей.
const (
	maxCommands       = 200  // всего
	maxLayouts        = 50   // всего
	maxBookmarks      = 100  // на профиль
	collectionNameMax = 80   // кодовых точек после trim
	commandTextMax    = 8192 // байт
	bookmarkPathMax   = 1024 // байт
	maxPanesPerTab    = 4
	maxLayoutPanes    = 50
)

// CollectionRequest — команда для Store.Collections. Вид Kind выбирает
// записи, действие Action — list, save или delete. После save ответ содержит
// savedId: ID 0 (или отсутствие поля) создаёт запись, ID больше 0 обновляет
// существующую; delete удаляет запись с ID. Поля, не относящиеся к виду,
// игнорируются.
type CollectionRequest struct {
	Kind      string      `json:"kind"`
	Action    string      `json:"action"`
	ID        int64       `json:"id"`
	Name      string      `json:"name"`
	Folder    string      `json:"folder"`
	Text      string      `json:"text"`
	Layout    SavedLayout `json:"layout"`
	ProfileID int64       `json:"profileId"`
	Path      string      `json:"path"`
}

// CollectionResult — ответ Store.Collections: все записи запрошенного вида.
// Items всегда не nil, чтобы в JSON получался [] вместо null; SavedID задан
// только после сохранения.
type CollectionResult struct {
	Items   []Item `json:"items"`
	SavedID int64  `json:"savedId,omitempty"`
}

// Item — запись одного вида. Вид Kind определяет, какие поля заполнены и
// попадают в JSON: у команды name, folder (пустой — без папки) и text, у
// раскладки name и layout, у закладки profileId и path.
type Item struct {
	Kind      string       `json:"-"`
	ID        int64        `json:"id"`
	Name      string       `json:"name,omitempty"`
	Folder    string       `json:"folder,omitempty"`
	Text      string       `json:"text,omitempty"`
	Layout    *SavedLayout `json:"layout,omitempty"`
	ProfileID int64        `json:"profileId,omitempty"`
	Path      string       `json:"path,omitempty"`
}

// MarshalJSON кодирует только поля вида записи. Пустая папка команды
// кодируется как "", а не исчезает из ответа.
func (i Item) MarshalJSON() ([]byte, error) {
	switch i.Kind {
	case KindCommands:
		return json.Marshal(struct {
			ID     int64  `json:"id"`
			Name   string `json:"name"`
			Folder string `json:"folder"`
			Text   string `json:"text"`
		}{i.ID, i.Name, i.Folder, i.Text})
	case KindLayouts:
		if i.Layout == nil {
			return nil, errors.New("раскладка записи не задана")
		}
		return json.Marshal(struct {
			ID     int64        `json:"id"`
			Name   string       `json:"name"`
			Layout *SavedLayout `json:"layout"`
		}{i.ID, i.Name, i.Layout})
	case KindBookmarks:
		return json.Marshal(struct {
			ID        int64  `json:"id"`
			ProfileID int64  `json:"profileId"`
			Path      string `json:"path"`
		}{i.ID, i.ProfileID, i.Path})
	}
	return nil, errors.New("неизвестный вид записи")
}

// SavedLayout — сохранённая рабочая область: вкладки с раскладками панелей.
// Хранятся только ссылки на профили: ни данных входа, ни адресов, путей,
// черновиков или вывода сеансов. Current — индекс активной вкладки, Focused —
// индекс листа внутри вкладки слева направо; оба отсчитываются с 0.
type SavedLayout struct {
	Current int        `json:"current"`
	Tabs    []SavedTab `json:"tabs"`
}

// SavedTab — вкладка сохранённой раскладки.
type SavedTab struct {
	Focused int  `json:"focused"`
	Tree    Tree `json:"tree"`
}

// Tree — узел раскладки вкладки: панель (Kind TreePane; ProfileID 0 — пустая
// панель) или разделение (Kind TreeSplit). Теги полей нужны для чтения
// запроса; в базу и в ответ узел кодируется канонически через MarshalJSON.
type Tree struct {
	Kind      string  `json:"kind"`
	ProfileID int64   `json:"profileId"`
	Direction string  `json:"direction"`
	Ratio     float64 `json:"ratio"`
	First     *Tree   `json:"first"`
	Second    *Tree   `json:"second"`
}

// MarshalJSON кодирует узел канонически: у панели только kind и profileId
// (0 — пустая панель), у разделения — kind, direction, ratio, first и second.
// Прочие поля не попадают ни в базу, ни в ответ.
func (t Tree) MarshalJSON() ([]byte, error) {
	switch t.Kind {
	case TreePane:
		return json.Marshal(struct {
			Kind      string `json:"kind"`
			ProfileID int64  `json:"profileId"`
		}{t.Kind, t.ProfileID})
	case TreeSplit:
		return json.Marshal(struct {
			Kind      string  `json:"kind"`
			Direction string  `json:"direction"`
			Ratio     float64 `json:"ratio"`
			First     *Tree   `json:"first"`
			Second    *Tree   `json:"second"`
		}{t.Kind, t.Direction, t.Ratio, t.First, t.Second})
	}
	return nil, errors.New("неизвестный узел раскладки")
}

// validate проверяет раскладку: хотя бы одна вкладка, от 1 до 4 панелей на
// вкладку, не более maxLayoutPanes всего, корректные индексы и доли
// разделений. Существование профилей не проверяется: раскладка хранит только
// ссылки, пропавший профиль показывает интерфейс.
func (l SavedLayout) validate() error {
	if len(l.Tabs) == 0 {
		return errors.New("в раскладке должна быть хотя бы одна вкладка")
	}
	if l.Current < 0 || l.Current >= len(l.Tabs) {
		return errors.New("текущая вкладка раскладки указана неверно")
	}
	total := 0
	for _, tab := range l.Tabs {
		panes, err := tab.Tree.panes(0)
		if err != nil {
			return err
		}
		if panes > maxPanesPerTab {
			return fmt.Errorf("во вкладке раскладки должно быть не более %d панелей", maxPanesPerTab)
		}
		if tab.Focused < 0 || tab.Focused >= panes {
			return errors.New("выбранная панель вкладки указана неверно")
		}
		total += panes
		if total > maxLayoutPanes {
			return fmt.Errorf("в раскладке должно быть не более %d панелей", maxLayoutPanes)
		}
	}
	return nil
}

// panes считает панели поддерева. Глубина ограничена: во вкладке из
// maxPanesPerTab панелей не бывает больше трёх уровней разделения.
func (t Tree) panes(depth int) (int, error) {
	if depth >= maxPanesPerTab {
		return 0, errors.New("раскладка вкладки вложена слишком глубоко")
	}
	switch t.Kind {
	case TreePane:
		if t.ProfileID < 0 {
			return 0, errors.New("профиль панели раскладки указан неверно")
		}
		return 1, nil
	case TreeSplit:
		if t.Direction != DirectionRight && t.Direction != DirectionDown {
			return 0, errors.New("направление разделения раскладки указано неверно")
		}
		if !(t.Ratio > 0 && t.Ratio < 1) {
			return 0, errors.New("доля разделения должна быть больше 0 и меньше 1")
		}
		if t.First == nil || t.Second == nil {
			return 0, errors.New("у разделения раскладки должны быть обе части")
		}
		first, err := t.First.panes(depth + 1)
		if err != nil {
			return 0, err
		}
		second, err := t.Second.panes(depth + 1)
		if err != nil {
			return 0, err
		}
		return first + second, nil
	}
	return 0, errors.New("неизвестный узел раскладки")
}

// collectionSchema — таблицы и триггеры локальных записей. Расширение
// аддитивное: user_version не меняется, сборка 0.3.7 игнорирует лишние объекты.
// Триггеры не оставляют закладки другому адресату: они удаляют их вместе с
// профилем и при смене узла входа (host, port, user). Переименование, папка,
// избранное и время использования профиля их не трогают.
var collectionSchema = []struct{ name, ddl string }{
	{"commands", `CREATE TABLE IF NOT EXISTS commands (
		id     INTEGER PRIMARY KEY AUTOINCREMENT,
		name   TEXT    NOT NULL,
		folder TEXT    NOT NULL DEFAULT '',
		text   TEXT    NOT NULL
	)`},
	{"layouts", `CREATE TABLE IF NOT EXISTS layouts (
		id     INTEGER PRIMARY KEY AUTOINCREMENT,
		name   TEXT    NOT NULL,
		layout TEXT    NOT NULL
	)`},
	{"bookmarks", `CREATE TABLE IF NOT EXISTS bookmarks (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		profile_id INTEGER NOT NULL,
		path       TEXT    NOT NULL,
		UNIQUE (profile_id, path)
	)`},
	{"bookmarks_profile_deleted", `CREATE TRIGGER IF NOT EXISTS bookmarks_profile_deleted
		AFTER DELETE ON profiles
		BEGIN DELETE FROM bookmarks WHERE profile_id = OLD.id; END`},
	{"bookmarks_profile_moved", `CREATE TRIGGER IF NOT EXISTS bookmarks_profile_moved
		AFTER UPDATE OF host, port, user ON profiles
		WHEN OLD.host IS NOT NEW.host OR OLD.port IS NOT NEW.port OR OLD.user IS NOT NEW.user
		BEGIN DELETE FROM bookmarks WHERE profile_id = OLD.id; END`},
}

// collectionObjects — имена всех объектов collectionSchema для поиска в
// sqlite_master.
var collectionObjects = func() string {
	names := make([]string, len(collectionSchema))
	for i, object := range collectionSchema {
		names[i] = "'" + object.name + "'"
	}
	return strings.Join(names, ", ")
}()

// Collections выполняет запрос к локальным записям интерфейса — шаблонам
// команд, сохранённым раскладкам и закладкам каталогов — и возвращает все
// записи запрошенного вида. При ошибке возвращается пустой список.
func (s *Store) Collections(req CollectionRequest) (CollectionResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.collections(&req)
	if err != nil {
		return CollectionResult{Items: []Item{}}, err
	}
	if req.Action != ActionSave {
		return CollectionResult{Items: items}, nil
	}
	return CollectionResult{Items: items, SavedID: req.ID}, nil
}

// collections проверяет запрос и выполняет его. Некорректный запрос не
// обращается к базе и ничего не меняет. Вызывается под s.mu.
func (s *Store) collections(req *CollectionRequest) ([]Item, error) {
	if err := req.check(); err != nil {
		return nil, err
	}
	if err := s.ensureCollections(); err != nil {
		return nil, err
	}
	switch req.Kind {
	case KindCommands:
		return s.commandCollection(req)
	case KindLayouts:
		return s.layoutCollection(req)
	case KindBookmarks:
		return s.bookmarkCollection(req)
	}
	return nil, errors.New("неизвестный вид записей")
}

// ensureCollections создаёт объекты collectionSchema при первом обращении.
// Открытие базы и работа профилей от них не зависят. Когда всё уже на месте,
// база не меняется, поэтому чтение работает и с базой, открытой только для
// чтения. Вызывается под s.mu.
func (s *Store) ensureCollections() error {
	var ready int
	err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name IN (` + collectionObjects + `)`).Scan(&ready)
	if err != nil {
		return fmt.Errorf("не удалось проверить локальные записи: %w", err)
	}
	if ready == len(collectionSchema) {
		return nil
	}
	for _, object := range collectionSchema {
		if _, err := s.db.Exec(object.ddl); err != nil {
			return fmt.Errorf("не удалось создать локальные записи: %w", err)
		}
	}
	return nil
}

// check проверяет вид, действие и поля запроса, не обращаясь к базе, и
// приводит текстовые поля к каноническому виду (trim).
func (req *CollectionRequest) check() error {
	switch req.Action {
	case ActionList, ActionSave, ActionDelete:
	default:
		return errors.New("неизвестное действие")
	}
	switch {
	case req.Action == ActionDelete && req.ID <= 0:
		return errors.New("не указана удаляемая запись")
	case req.Action == ActionSave && req.ID < 0:
		return errors.New("некорректный номер записи")
	}
	switch req.Kind {
	case KindCommands:
		return req.checkCommand()
	case KindLayouts:
		return req.checkLayout()
	case KindBookmarks:
		return req.checkBookmark()
	}
	return errors.New("неизвестный вид записей")
}

// checkCommand проверяет шаблон команды: имя — 1–80 кодовых точек после trim,
// папка — до 80 кодовых точек или пустая, текст — одна непустая строка до
// commandTextMax байт без переводов строк и управляющих символов. Параметры
// подставляет только интерфейс; текст хранится как есть.
func (req *CollectionRequest) checkCommand() error {
	if req.Action != ActionSave {
		return nil
	}
	var err error
	if req.Name, err = checkCollectionText(req.Name, "имя команды"); err != nil {
		return err
	}
	if req.Folder, err = checkCollectionText(req.Folder, "имя папки команды"); err != nil {
		return err
	}
	switch {
	case req.Name == "":
		return errors.New("укажите имя команды")
	case strings.TrimSpace(req.Text) == "":
		return errors.New("укажите текст команды")
	case !validCollectionString(req.Text):
		return errors.New("текст команды должен быть одной строкой без управляющих символов")
	case len(req.Text) > commandTextMax:
		return fmt.Errorf("текст команды должен содержать не более %d байт", commandTextMax)
	}
	return nil
}

// checkLayout проверяет имя раскладки и её структуру.
func (req *CollectionRequest) checkLayout() error {
	if req.Action != ActionSave {
		return nil
	}
	var err error
	if req.Name, err = checkCollectionText(req.Name, "имя раскладки"); err != nil {
		return err
	}
	if req.Name == "" {
		return errors.New("укажите имя раскладки")
	}
	return req.Layout.validate()
}

// checkBookmark требует профиль для любого действия с закладками и проверяет
// путь при сохранении: абсолютный удалённый путь в каноническом виде.
func (req *CollectionRequest) checkBookmark() error {
	if req.ProfileID <= 0 {
		return errors.New("закладки доступны только для профиля подключения")
	}
	if req.Action != ActionSave {
		return nil
	}
	// Путь приходит от RealPath. В отличие от названия команды, пробел в
	// конце здесь часть имени: «/srv/app » и «/srv/app» — разные каталоги.
	switch {
	case req.Path == "":
		return errors.New("укажите путь закладки")
	case !strings.HasPrefix(req.Path, "/"):
		return errors.New("путь закладки должен быть абсолютным и начинаться с «/»")
	case !validCollectionString(req.Path):
		return errors.New("путь закладки содержит недопустимые символы")
	}
	req.Path = path.Clean(req.Path)
	if len(req.Path) > bookmarkPathMax {
		return fmt.Errorf("путь закладки должен содержать не более %d байт", bookmarkPathMax)
	}
	return nil
}

// checkCollectionText проверяет имя или папку записи: после trim не более
// collectionNameMax кодовых точек. Пустое значение допускается.
func checkCollectionText(value, what string) (string, error) {
	value = strings.TrimSpace(value)
	switch {
	case !validCollectionString(value):
		return "", fmt.Errorf("%s содержит недопустимые символы", what)
	case utf8.RuneCountInString(value) > collectionNameMax:
		return "", fmt.Errorf("%s должно содержать не более %d символов", what, collectionNameMax)
	}
	return value, nil
}

// validCollectionString допускает корректный UTF-8 без управляющих символов,
// переводов строк и невидимых format-символов — те же правила, что у меток
// окружения.
func validCollectionString(value string) bool {
	return utf8.ValidString(value) && strings.IndexFunc(value, func(r rune) bool { return !validLabelRune(r) }) < 0
}

// commandCollection выполняет действие над шаблонами команд и возвращает
// все команды. Вызывается под s.mu после проверки запроса.
func (s *Store) commandCollection(req *CollectionRequest) ([]Item, error) {
	var err error
	switch req.Action {
	case ActionSave:
		err = s.saveCommand(req)
	case ActionDelete:
		err = s.deleteCommand(req.ID)
	}
	if err != nil {
		return nil, err
	}
	return s.loadCommands()
}

// saveCommand создаёт команду (ID 0) или обновляет существующую и задаёт
// req.ID. Лимит проверяется в том же операторе, что и вставка.
func (s *Store) saveCommand(req *CollectionRequest) error {
	if req.ID > 0 {
		res, err := s.db.Exec(`UPDATE commands SET name = ?, folder = ?, text = ? WHERE id = ?`,
			req.Name, req.Folder, req.Text, req.ID)
		if err != nil {
			return fmt.Errorf("не удалось сохранить команду: %w", err)
		}
		return requireRow(res, "команда не найдена")
	}
	res, err := s.db.Exec(`INSERT INTO commands (name, folder, text)
		SELECT ?, ?, ? WHERE (SELECT count(*) FROM commands) < ?`,
		req.Name, req.Folder, req.Text, maxCommands)
	if err != nil {
		return fmt.Errorf("не удалось сохранить команду: %w", err)
	}
	return inserted(req, res, fmt.Sprintf("достигнут предел числа команд (%d)", maxCommands))
}

func (s *Store) deleteCommand(id int64) error {
	res, err := s.db.Exec(`DELETE FROM commands WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("не удалось удалить команду: %w", err)
	}
	return requireRow(res, "команда не найдена")
}

// loadCommands возвращает команды, сгруппированные по папке: сначала папка,
// затем имя, оба без учёта регистра. Вызывается под s.mu.
func (s *Store) loadCommands() ([]Item, error) {
	rows, err := s.db.Query(`SELECT id, name, folder, text FROM commands`)
	if err != nil {
		return nil, fmt.Errorf("не удалось загрузить команды: %w", err)
	}
	defer rows.Close()

	items := []Item{}
	for rows.Next() {
		var item Item
		if err := rows.Scan(&item.ID, &item.Name, &item.Folder, &item.Text); err != nil {
			return nil, fmt.Errorf("не удалось загрузить команды: %w", err)
		}
		item.Kind = KindCommands
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("не удалось загрузить команды: %w", err)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if a, b := items[i].Folder, items[j].Folder; a != b {
			return lessText(a, b)
		}
		return lessText(items[i].Name, items[j].Name)
	})
	return items, nil
}

// layoutCollection выполняет действие над сохранёнными раскладками и
// возвращает все раскладки. Вызывается под s.mu после проверки запроса.
func (s *Store) layoutCollection(req *CollectionRequest) ([]Item, error) {
	var err error
	switch req.Action {
	case ActionSave:
		err = s.saveLayout(req)
	case ActionDelete:
		err = s.deleteLayout(req.ID)
	}
	if err != nil {
		return nil, err
	}
	return s.loadLayouts()
}

// saveLayout создаёт раскладку (ID 0) или обновляет существующую и задаёт
// req.ID. В базу попадает канонический JSON только разрешённых полей.
func (s *Store) saveLayout(req *CollectionRequest) error {
	data, err := json.Marshal(req.Layout)
	if err != nil {
		return fmt.Errorf("не удалось закодировать раскладку: %w", err)
	}
	if req.ID > 0 {
		res, err := s.db.Exec(`UPDATE layouts SET name = ?, layout = ? WHERE id = ?`,
			req.Name, string(data), req.ID)
		if err != nil {
			return fmt.Errorf("не удалось сохранить раскладку: %w", err)
		}
		return requireRow(res, "раскладка не найдена")
	}
	res, err := s.db.Exec(`INSERT INTO layouts (name, layout)
		SELECT ?, ? WHERE (SELECT count(*) FROM layouts) < ?`,
		req.Name, string(data), maxLayouts)
	if err != nil {
		return fmt.Errorf("не удалось сохранить раскладку: %w", err)
	}
	return inserted(req, res, fmt.Sprintf("достигнут предел числа раскладок (%d)", maxLayouts))
}

func (s *Store) deleteLayout(id int64) error {
	res, err := s.db.Exec(`DELETE FROM layouts WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("не удалось удалить раскладку: %w", err)
	}
	return requireRow(res, "раскладка не найдена")
}

// loadLayouts возвращает раскладки по имени без учёта регистра. Запись,
// которую эта сборка не понимает, не показывается, но и не удаляется.
// Вызывается под s.mu.
func (s *Store) loadLayouts() ([]Item, error) {
	rows, err := s.db.Query(`SELECT id, name, layout FROM layouts`)
	if err != nil {
		return nil, fmt.Errorf("не удалось загрузить раскладки: %w", err)
	}
	defer rows.Close()

	items := []Item{}
	for rows.Next() {
		var item Item
		var data string
		if err := rows.Scan(&item.ID, &item.Name, &data); err != nil {
			return nil, fmt.Errorf("не удалось загрузить раскладки: %w", err)
		}
		layout := new(SavedLayout)
		if json.Unmarshal([]byte(data), layout) != nil || layout.validate() != nil {
			continue
		}
		item.Kind, item.Layout = KindLayouts, layout
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("не удалось загрузить раскладки: %w", err)
	}
	sortByName(items, func(i Item) string { return i.Name })
	return items, nil
}

// bookmarkCollection выполняет действие над закладками текущего профиля и
// возвращает их. Другие профили не видны. Вызывается под s.mu после проверки
// запроса.
func (s *Store) bookmarkCollection(req *CollectionRequest) ([]Item, error) {
	var err error
	switch req.Action {
	case ActionSave:
		err = s.saveBookmark(req)
	case ActionDelete:
		err = s.deleteBookmark(req)
	}
	if err != nil {
		return nil, err
	}
	return s.loadBookmarks(req.ProfileID)
}

// saveBookmark создаёт закладку (ID 0) или обновляет существующую того же
// профиля и задаёт req.ID. Путь уникален для профиля; существование профиля
// и лимит проверяются в том же операторе, что и вставка.
func (s *Store) saveBookmark(req *CollectionRequest) error {
	if req.ID > 0 {
		res, err := s.db.Exec(`UPDATE bookmarks SET path = ? WHERE id = ? AND profile_id = ?`,
			req.Path, req.ID, req.ProfileID)
		if err != nil {
			return bookmarkSaveError(err)
		}
		return requireRow(res, "закладка не найдена")
	}
	res, err := s.db.Exec(`INSERT INTO bookmarks (profile_id, path)
		SELECT ?, ? WHERE EXISTS(SELECT 1 FROM profiles WHERE id = ?)
			AND (SELECT count(*) FROM bookmarks WHERE profile_id = ?) < ?`,
		req.ProfileID, req.Path, req.ProfileID, req.ProfileID, maxBookmarks)
	if err != nil {
		return bookmarkSaveError(err)
	}
	id, err := insertedID(res)
	if err != nil {
		return err
	}
	if id == 0 {
		// Профиль исчез либо предел достигнут: вставка с условиями их не различает.
		// Второй экземпляр мог удалить профиль, пока открыт каталог.
		exists, err := profileExists(s.db, req.ProfileID)
		if err != nil {
			return err
		}
		if !exists {
			return errors.New("профиль не найден")
		}
		return fmt.Errorf("достигнут предел числа закладок для профиля (%d)", maxBookmarks)
	}
	req.ID = id
	return nil
}

// bookmarkSaveError отличает повтор пути от прочих ошибок записи.
func bookmarkSaveError(err error) error {
	if isUniqueViolation(err) {
		return errors.New("закладка на этот путь уже существует")
	}
	return fmt.Errorf("не удалось сохранить закладку: %w", err)
}

func (s *Store) deleteBookmark(req *CollectionRequest) error {
	res, err := s.db.Exec(`DELETE FROM bookmarks WHERE id = ? AND profile_id = ?`, req.ID, req.ProfileID)
	if err != nil {
		return fmt.Errorf("не удалось удалить закладку: %w", err)
	}
	return requireRow(res, "закладка не найдена")
}

// loadBookmarks возвращает закладки профиля по пути без учёта регистра.
// Вызывается под s.mu.
func (s *Store) loadBookmarks(profileID int64) ([]Item, error) {
	rows, err := s.db.Query(`SELECT id, profile_id, path FROM bookmarks WHERE profile_id = ?`, profileID)
	if err != nil {
		return nil, fmt.Errorf("не удалось загрузить закладки: %w", err)
	}
	defer rows.Close()

	items := []Item{}
	for rows.Next() {
		var item Item
		if err := rows.Scan(&item.ID, &item.ProfileID, &item.Path); err != nil {
			return nil, fmt.Errorf("не удалось загрузить закладки: %w", err)
		}
		item.Kind = KindBookmarks
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("не удалось загрузить закладки: %w", err)
	}
	sortByName(items, func(i Item) string { return i.Path })
	return items, nil
}

// profileExists сообщает, сохранён ли профиль с номером id.
func profileExists(q querier, id int64) (bool, error) {
	var exists int
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM profiles WHERE id = ?)`, id).Scan(&exists); err != nil {
		return false, fmt.Errorf("не удалось проверить профиль: %w", err)
	}
	return exists != 0, nil
}

// requireRow сообщает missing, если UPDATE или DELETE не затронул ни одной
// строки.
func requireRow(res sql.Result, missing string) error {
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New(missing)
	}
	return nil
}

// inserted запоминает в req.ID номер новой записи; если вставка с условием
// не добавила ни одной строки — возвращает limit.
func inserted(req *CollectionRequest, res sql.Result, limit string) error {
	id, err := insertedID(res)
	if err != nil {
		return err
	}
	if id == 0 {
		return errors.New(limit)
	}
	req.ID = id
	return nil
}

// insertedID возвращает номер новой записи или 0, если строк не было.
func insertedID(res sql.Result) (int64, error) {
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, nil
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("не удалось получить номер записи: %w", err)
	}
	return id, nil
}

// lessText сравнивает строки без учёта регистра, при равенстве — точно.
func lessText(a, b string) bool {
	x, y := strings.ToLower(a), strings.ToLower(b)
	if x == y {
		return a < b
	}
	return x < y
}
