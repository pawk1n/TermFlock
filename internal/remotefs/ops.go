package remotefs

import (
	"errors"
	"fmt"
	"os"
	"path"

	"github.com/pkg/sftp"
)

// Mkdir создаёт папку name в каталоге dir (пустой dir — домашний).
// Имя не должно существовать: занятое именем файлом или папкой —
// ошибка, перезапись и переопределение чужих элементов запрещены.
func Mkdir(c *sftp.Client, dir, name string) error {
	if err := checkClient(c); err != nil {
		return err
	}
	if err := checkName(name); err != nil {
		return fmt.Errorf("создание папки: %w", err)
	}
	parent, err := realDir(c, dir)
	if err != nil {
		return err
	}
	target := path.Join(parent, name)
	taken, err := targetTaken(c, target, name)
	if err != nil {
		return err
	}
	if taken {
		return fmt.Errorf("имя %q уже занято", name)
	}
	if err := c.Mkdir(target); err != nil {
		return fmt.Errorf("создание папки %q: %w", name, err)
	}
	return nil
}

// Rename переименовывает элемент name в newName внутри каталога dir
// (пустой dir — домашний). Ссылка переименовывается как ссылка, не
// затрагивая свою цель. Перезапись запрещена: занятое newName — ошибка,
// чужие файлы не трогаются. Оба имени — одиночные сегменты, поэтому
// переименование не выходит за пределы каталога dir.
func Rename(c *sftp.Client, dir, name, newName string) error {
	if err := checkClient(c); err != nil {
		return err
	}
	if err := checkName(name); err != nil {
		return fmt.Errorf("переименование: %w", err)
	}
	if err := checkName(newName); err != nil {
		return fmt.Errorf("переименование: %w", err)
	}
	parent, err := realDir(c, dir)
	if err != nil {
		return err
	}
	source := path.Join(parent, name)
	if _, err := lstatTarget(c, source, name); err != nil {
		return err
	}
	dest := path.Join(parent, newName)
	taken, err := targetTaken(c, dest, newName)
	if err != nil {
		return err
	}
	if taken {
		return fmt.Errorf("имя %q уже занято", newName)
	}
	if err := c.Rename(source, dest); err != nil {
		return fmt.Errorf("переименование %q в %q: %w", name, newName, err)
	}
	return nil
}

// Remove удаляет файл, ссылку или пустую папку name в каталоге dir
// (пустой dir — домашний). Рекурсивного удаления нет: непустая папка —
// ошибка. Сокеты, устройства и прочие «не файлы» не удаляются, чтобы не
// задеть системные объекты. Тип определяется по Lstat, ссылки
// удаляются как ссылки, цели не трогаются.
func Remove(c *sftp.Client, dir, name string) error {
	if err := checkClient(c); err != nil {
		return err
	}
	if err := checkName(name); err != nil {
		return fmt.Errorf("удаление: %w", err)
	}
	parent, err := realDir(c, dir)
	if err != nil {
		return err
	}
	target := path.Join(parent, name)
	info, err := lstatTarget(c, target, name)
	if err != nil {
		return err
	}
	switch kindOf(info.Mode()) {
	case KindDir:
		if err := removeEmptyDir(c, target, name); err != nil {
			return err
		}
	case KindFile, KindLink:
		if err := c.Remove(target); err != nil {
			return fmt.Errorf("удаление %q: %w", name, err)
		}
	default:
		return fmt.Errorf("%q — не файл, ссылка или папка; удаление не поддерживается", name)
	}
	return nil
}

// removeEmptyDir проверяет, что папка пуста, и удаляет её. Между
// проверкой и удалением что-то может появиться — тогда сервер сам
// откажет удалять непустую папку, и ошибка вернётся пользователю.
func removeEmptyDir(c *sftp.Client, target, name string) error {
	entries, err := c.ReadDir(target)
	if err != nil {
		return fmt.Errorf("чтение папки %q: %w", name, err)
	}
	if len(entries) > 0 {
		return fmt.Errorf("папка %q не пуста", name)
	}
	if err := c.RemoveDirectory(target); err != nil {
		return fmt.Errorf("удаление папки %q: %w", name, err)
	}
	return nil
}

// lstatTarget возвращает Lstat-атрибуты элемента target с именем name
// или понятную ошибку, если элемента нет.
func lstatTarget(c *sftp.Client, target, name string) (os.FileInfo, error) {
	info, err := c.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("элемент %q не найден", name)
	}
	if err != nil {
		return nil, fmt.Errorf("проверка %q на сервере: %w", name, err)
	}
	return info, nil
}

// targetTaken сообщает, занято ли имя target (без учёта типа элемента).
func targetTaken(c *sftp.Client, target, name string) (bool, error) {
	_, err := c.Lstat(target)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("проверка %q на сервере: %w", name, err)
	}
	return false, nil
}
