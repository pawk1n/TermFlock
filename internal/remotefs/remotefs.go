// Package remotefs реализует файловые операции TermFlock поверх
// SFTP-клиента github.com/pkg/sftp: просмотр каталога, создание папок,
// переименование, удаление и потоковую передачу файлов в обе стороны.
//
// Соединением пакет не владеет: *sftp.Client открывает, держит и
// закрывает вызывающий код (мост Wails); таймауты тоже его забота.
// Каждая операция действует внутри каталога dir (пустой dir — домашний
// каталог SFTP-сессии, путь канонизируется RealPath): имена элементов
// обязаны быть одиночными сегментами без NUL и без «.»/«..», поэтому
// пути не уходят в родительские каталоги и не задевают чужие файлы.
// Перезапись существующих элементов запрещена везде, включая rename;
// передаются только обычные файлы, ссылки распознаются и отклоняются.
//
// Ошибки — понятные по-русски, исходная причина обёрнута через %w.
package remotefs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pkg/sftp"
)

// Типы элементов каталога (значения Entry.Kind).
const (
	KindDir   = "dir"   // папка
	KindFile  = "file"  // обычный файл
	KindLink  = "link"  // символическая ссылка
	KindOther = "other" // сокет, устройство и прочее
)

// Entry — один элемент удалённого каталога. Поля попадают в JSON как
// есть: kind — одна из констант Kind*; size — байты (для папок и ссылок
// зависит от сервера); mtime — секунды Unix; mode — девять бит прав в
// виде «rwxr-xr-x»; owner — «uid:gid» (серверы без этих атрибутов дают
// «0:0»). Имена передаются без преобразований.
type Entry struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	Mode  string `json:"mode"`
	Owner string `json:"owner"`
}

// Listing — результат List: Path — канонический путь каталога
// (RealPath), Entries — элементы без «.» и «..»; пустой каталог даёт
// пустой, но не nil-срез, папки идут впереди остальных.
type Listing struct {
	Path    string  `json:"path"`
	Entries []Entry `json:"entries"`
	Skipped int     `json:"skipped,omitempty"`
}

// List возвращает содержимое каталога dir: пустой dir задаёт домашний
// каталог SFTP-сессии. Сортировка — папки вперёд, дальше по имени без
// учёта регистра. ctx прерывает чтение: уже полученные элементы
// отбрасываются, возвращается ошибка отмены.
func List(ctx context.Context, c *sftp.Client, dir string) (Listing, error) {
	ctx = ctxOrBackground(ctx)
	if err := checkClient(c); err != nil {
		return Listing{}, err
	}
	if err := ctx.Err(); err != nil {
		return Listing{}, canceled(err)
	}
	real, err := realDir(c, dir)
	if err != nil {
		return Listing{}, err
	}
	infos, err := c.ReadDirContext(ctx, real)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Listing{}, canceled(ctxErr)
		}
		return Listing{}, fmt.Errorf("чтение каталога %s: %w", real, err)
	}
	list := Listing{Path: real, Entries: make([]Entry, 0, len(infos))}
	for _, info := range infos {
		// Lossy UTF-8 conversion could make delete/rename address another file.
		if checkName(info.Name()) != nil {
			list.Skipped++
			continue
		}
		list.Entries = append(list.Entries, newEntry(info))
	}
	sortEntries(list.Entries)
	return list, nil
}

// newEntry переводит атрибуты SFTP-элемента в Entry.
func newEntry(info os.FileInfo) Entry {
	return Entry{
		Name:  info.Name(),
		Kind:  kindOf(info.Mode()),
		Size:  info.Size(),
		Mtime: info.ModTime().Unix(),
		Mode:  permString(info.Mode()),
		Owner: ownerString(info),
	}
}

// kindOf определяет тип элемента по битам режима. Ссылки проверяются
// первыми: ссылка на папку должна остаться ссылкой, а не папкой.
func kindOf(mode os.FileMode) string {
	switch {
	case mode&os.ModeSymlink != 0:
		return KindLink
	case mode.IsDir():
		return KindDir
	case mode.IsRegular():
		return KindFile
	default:
		return KindOther
	}
}

// permString печатает девять бит прав в стиле «rwxr-xr-x». Специальные
// биты (setuid и т. п.) не показываются — только rwx для владельца,
// группы и остальных.
func permString(mode os.FileMode) string {
	const chars = "rwxrwxrwx"
	perm := mode.Perm()
	var b strings.Builder
	b.Grow(len(chars))
	for i, c := range chars {
		if perm&(1<<uint(8-i)) != 0 {
			b.WriteByte(byte(c))
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// ownerString возвращает «uid:gid» из сырых атрибутов SFTP. Серверы
// Windows и серверы, не присылающие атрибуты владельца, дают «0:0».
func ownerString(info os.FileInfo) string {
	stat, ok := info.Sys().(*sftp.FileStat)
	if !ok {
		return "0:0"
	}
	return strconv.FormatUint(uint64(stat.UID), 10) + ":" + strconv.FormatUint(uint64(stat.GID), 10)
}

// sortEntries ставит папки вперёд, остальные элементы сортирует по
// имени без учёта регистра (при равенстве — по точному имени, чтобы
// порядок был устойчивым).
func sortEntries(entries []Entry) {
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if (a.Kind == KindDir) != (b.Kind == KindDir) {
			return a.Kind == KindDir
		}
		la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if la != lb {
			return la < lb
		}
		return a.Name < b.Name
	})
}

// realDir возвращает канонический путь каталога: пустой dir — домашний
// каталог сессии (RealPath «.»), любой другой — RealPath(dir), так что
// «.» и «..» в пути раскрываются, а симлинки адресуются по цели.
func realDir(c *sftp.Client, dir string) (string, error) {
	if dir == "" {
		dir = "."
	}
	if !utf8.ValidString(dir) || strings.ContainsRune(dir, 0) {
		return "", errors.New("недопустимый путь к каталогу")
	}
	real, err := c.RealPath(dir)
	if err != nil {
		return "", fmt.Errorf("определение пути %q: %w", dir, err)
	}
	if real == "" || !utf8.ValidString(real) || strings.ContainsRune(real, 0) {
		return "", errors.New("сервер вернул недопустимый путь к каталогу")
	}
	return real, nil
}

// checkName отклоняет имена, которые не могут быть одиночным элементом
// каталога: пустые, «.» и «..», с нулевым символом или разделителем
// пути. Обратную косую черту некоторые серверы считают разделителем.
func checkName(name string) error {
	switch {
	case name == "":
		return errors.New("пустое имя")
	case name == "." || name == "..":
		return fmt.Errorf("имя %q не допускается", name)
	case !utf8.ValidString(name):
		return errors.New("имя не в UTF-8")
	case strings.ContainsRune(name, 0):
		return errors.New("имя содержит нулевой символ")
	case strings.ContainsAny(name, `/\`):
		return fmt.Errorf("имя %q содержит разделитель пути", name)
	}
	return nil
}

// checkClient отклоняет отсутствующий SFTP-клиент понятной ошибкой
// вместо паники.
func checkClient(c *sftp.Client) error {
	if c == nil {
		return errors.New("нет открытого SFTP-соединения")
	}
	return nil
}

// ctxOrBackground заменяет nil-контекст фоновым, чтобы вызов без
// отменяемого контекста не паниковал.
func ctxOrBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// canceled оформляет ошибку отмены операции.
func canceled(err error) error {
	return fmt.Errorf("операция отменена: %w", err)
}
