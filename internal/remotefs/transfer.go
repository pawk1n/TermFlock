package remotefs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"

	"github.com/pkg/sftp"
)

// chunkSize — размер блока потоковой передачи. Достаточно крупный,
// чтобы не тратить время на лишние вызовы, и достаточно мелкий, чтобы
// отмена контекстом и прогресс реагировали без задержки.
const chunkSize = 1 << 20

// Upload загружает локальный файл localPath в каталог dir (пустой dir —
// домашний) под его базовым именем (filepath.Base). localPath —
// доверенный абсолютный путь из диалогов Go; загружаются только обычные
// файлы. Если имя уже занято на сервере — ошибка, перезапись запрещена
// (SSH_FXF_EXCL страхует и от гонки между проверкой и созданием).
//
// Данные идут потоком блоками по chunkSize; progress вызывается в
// начале (0, total) и после каждого записанного блока. Отмена по ctx
// прерывает передачу, и неполный файл на сервере удаляется, если
// соединение ещё живо.
func Upload(ctx context.Context, c *sftp.Client, dir, localPath string, progress func(done, total int64)) error {
	ctx = ctxOrBackground(ctx)
	if err := checkClient(c); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return canceled(err)
	}
	name := filepath.Base(localPath)
	if err := checkName(name); err != nil {
		return fmt.Errorf("загрузка %s: %w", localPath, err)
	}
	info, err := os.Lstat(localPath)
	if err != nil {
		return fmt.Errorf("локальный файл %s: %w", localPath, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("загрузка поддерживает только обычные файлы: %s", localPath)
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
		return fmt.Errorf("на сервере уже есть %q", name)
	}
	local, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("локальный файл %s: %w", localPath, err)
	}
	defer local.Close()

	remote, err := c.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return fmt.Errorf("создание %q на сервере: %w", name, err)
	}

	total := info.Size()
	if progress != nil {
		progress(0, total)
	}
	err = copyStream(ctx, local, remote, progress, total,
		"чтение локального файла "+localPath, "запись на сервер")

	// Close фиксирует хвост записи; ошибка закрытия — тоже ошибка
	// передачи.
	closeErr := remote.Close()
	if err == nil && closeErr != nil {
		err = fmt.Errorf("завершение записи %q на сервере: %w", name, closeErr)
	}
	if err != nil {
		// Убираем неполный файл, пока соединение живо; если не вышло —
		// основной ошибке это не помеха.
		_ = c.Remove(target)
	}
	return err
}

// Download скачивает файл name из каталога dir (пустой dir — домашний)
// в локальный путь localPath — доверенный абсолютный путь из диалогов
// Go. Скачиваются только обычные файлы: ссылки отклоняются без
// разыменования (Lstat), папки — тоже. Если localPath уже существует —
// ошибка, перезапись запрещена.
//
// Данные идут потоком блоками по chunkSize; progress вызывается в
// начале (0, total) и после каждого записанного блока. Отмена по ctx
// прерывает передачу, и неполный локальный файл удаляется.
func Download(ctx context.Context, c *sftp.Client, dir, name, localPath string, progress func(done, total int64)) error {
	ctx = ctxOrBackground(ctx)
	if err := checkClient(c); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return canceled(err)
	}
	if err := checkName(name); err != nil {
		return fmt.Errorf("скачивание: %w", err)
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
	case KindFile:
	case KindLink:
		return fmt.Errorf("%q — ссылка: скачивание ссылок не поддерживается", name)
	case KindDir:
		return fmt.Errorf("%q — папка, а не файл", name)
	default:
		return fmt.Errorf("%q — не обычный файл", name)
	}
	if _, err := os.Stat(localPath); err == nil {
		return fmt.Errorf("локальный путь уже занят: %s", localPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("локальный файл %s: %w", localPath, err)
	}

	remote, err := c.Open(target)
	if err != nil {
		return fmt.Errorf("открытие %q на сервере: %w", name, err)
	}
	defer remote.Close()

	// O_EXCL закрывает гонку между проверкой и созданием локального
	// файла.
	local, err := os.OpenFile(
		localPath,
		os.O_WRONLY|os.O_CREATE|os.O_EXCL,
		0o600,
	)
	if err != nil {
		return fmt.Errorf("локальный файл %s: %w", localPath, err)
	}

	total := info.Size()
	if progress != nil {
		progress(0, total)
	}
	err = copyStream(ctx, remote, local, progress, total,
		"чтение с сервера", "запись в локальный файл "+localPath)

	closeErr := local.Close()
	if err == nil && closeErr != nil {
		err = fmt.Errorf("завершение записи %s: %w", localPath, closeErr)
	}
	if err != nil {
		// Убираем неполный локальный файл, если получилось; основная
		// ошибка важнее.
		_ = os.Remove(localPath)
	}
	return err
}

// copyStream копирует данные из r в w блоками по chunkSize: перед
// каждым блоком проверяется отмена по ctx, после каждого блока
// вызывается progress. Ошибки чтения и записи оборачиваются
// префиксами readErr и writeErr с исходной причиной.
func copyStream(ctx context.Context, r io.Reader, w io.Writer, progress func(done, total int64), total int64, readErr, writeErr string) error {
	buf := make([]byte, chunkSize)
	var done int64
	for {
		if err := ctx.Err(); err != nil {
			return canceled(err)
		}
		n, rerr := r.Read(buf)
		if err := ctx.Err(); err != nil {
			return canceled(err)
		}
		if n > 0 {
			if done+int64(n) > total {
				return errors.New("размер файла изменился во время передачи")
			}
			if written, werr := w.Write(buf[:n]); werr != nil {
				return fmt.Errorf("%s: %w", writeErr, werr)
			} else if written != n {
				return fmt.Errorf("%s: %w", writeErr, io.ErrShortWrite)
			}
			done += int64(n)
			if progress != nil {
				progress(done, total)
			}
		}
		if rerr == io.EOF {
			if done != total {
				return fmt.Errorf("%s: %w", readErr, io.ErrUnexpectedEOF)
			}
			return nil
		}
		if rerr != nil {
			return fmt.Errorf("%s: %w", readErr, rerr)
		}
	}
}
