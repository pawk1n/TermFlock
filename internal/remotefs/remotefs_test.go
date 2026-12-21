package remotefs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// newClient поднимает SFTP-сервер пакета github.com/pkg/sftp поверх
// net.Pipe с рабочим каталогом root: обмен пакетами настоящий, но без
// сети и без файлов за пределами root. Все проверки идут по обычным
// путям root через локальную ФС.
func newClient(t *testing.T, root string) *sftp.Client {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	server, err := sftp.NewServer(serverConn, sftp.WithServerWorkingDirectory(root))
	if err != nil {
		clientConn.Close()
		serverConn.Close()
		t.Fatalf("sftp-сервер: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve()
	}()
	t.Cleanup(func() {
		clientConn.Close()
		server.Close()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("sftp-сервер не остановился")
		}
	})
	client, err := sftp.NewClientPipe(clientConn, clientConn)
	if err != nil {
		t.Fatalf("sftp-клиент: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// progressLog запоминает вызовы progress для проверки хода передачи.
type progressLog struct {
	calls [][2]int64
}

func (p *progressLog) cb(done, total int64) {
	p.calls = append(p.calls, [2]int64{done, total})
}

// check требует: первый вызов (0, total), последний (total, total),
// done строго растёт.
func (p *progressLog) check(t *testing.T, total int64) {
	t.Helper()
	if len(p.calls) < 2 {
		t.Fatalf("прогресс вызван всего %d раз, ожидался хотя бы старт и финиш", len(p.calls))
	}
	if p.calls[0] != [2]int64{0, total} {
		t.Fatalf("первый вызов прогресса = %v, хочу {0 %d}", p.calls[0], total)
	}
	if last := p.calls[len(p.calls)-1]; last != [2]int64{total, total} {
		t.Fatalf("последний вызов прогресса = %v, хочу {%d %d}", last, total, total)
	}
	for i := 1; i < len(p.calls); i++ {
		if p.calls[i][0] <= p.calls[i-1][0] {
			t.Fatalf("прогресс не растёт: %v после %v", p.calls[i], p.calls[i-1])
		}
	}
}

// testPayload даёт детерминированные байты заданного размера.
func testPayload(size int) []byte {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i*31 + i/251)
	}
	return data
}

func entryByName(t *testing.T, l Listing, name string) Entry {
	t.Helper()
	for _, e := range l.Entries {
		if e.Name == name {
			return e
		}
	}
	t.Fatalf("элемент %q не найден в %s: %+v", name, l.Path, l.Entries)
	return Entry{}
}

func namesOf(l Listing) []string {
	names := make([]string, len(l.Entries))
	for i, e := range l.Entries {
		names[i] = e.Name
	}
	return names
}

func TestListHomeSortingAndFields(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	if err := os.WriteFile(filepath.Join(root, "zeta.txt"), []byte("z"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Alpha.txt"), []byte("alphabet"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "Beta dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Beta dir", "inner.txt"), []byte("i"), 0o644); err != nil {
		t.Fatal(err)
	}

	l, err := List(context.Background(), c, "")
	if err != nil {
		t.Fatalf("List домашнего каталога: %v", err)
	}
	if l.Path == "" || !strings.HasPrefix(l.Path, "/") {
		t.Fatalf("путь листинга %q не похож на RealPath", l.Path)
	}
	home := l.Path
	want := []string{"Beta dir", "Alpha.txt", "zeta.txt"}
	if got := namesOf(l); !equalStrings(got, want) {
		t.Fatalf("порядок элементов = %v, хочу %v (папки вперёд, потом по имени)", got, want)
	}
	for _, e := range l.Entries {
		if e.Name == "." || e.Name == ".." {
			t.Fatalf("в листинге служебное имя %q", e.Name)
		}
	}

	e := entryByName(t, l, "Alpha.txt")
	if e.Kind != KindFile || e.Size != 8 {
		t.Fatalf("Alpha.txt = %+v, хочу файл размером 8", e)
	}
	now := time.Now().Unix()
	if e.Mtime < now-3600 || e.Mtime > now+3600 {
		t.Fatalf("mtime %d вне разумного диапазона", e.Mtime)
	}
	if len(e.Mode) != 9 || strings.Trim(e.Mode, "rwx-") != "" {
		t.Fatalf("mode %q не похож на «rwxr-xr-x»", e.Mode)
	}
	if !validOwner(e.Owner) {
		t.Fatalf("owner %q не вида uid:gid", e.Owner)
	}
	d := entryByName(t, l, "Beta dir")
	if d.Kind != KindDir {
		t.Fatalf("Beta dir = %+v, хочу папку", d)
	}

	// Подкаталог: и каталог в dir, и листинг его содержимого.
	sub, err := List(context.Background(), c, home+"/Beta dir")
	if err != nil {
		t.Fatalf("List подкаталога: %v", err)
	}
	if sub.Path != home+"/Beta dir" || !equalStrings(namesOf(sub), []string{"inner.txt"}) {
		t.Fatalf("подкаталог = %+v", sub)
	}
	// Хвостовой слэш не ломает путь.
	again, err := List(context.Background(), c, home+"/")
	if err != nil || again.Path != home {
		t.Fatalf("List с хвостовым слэшем: %v %+v", err, again)
	}

	// Пустой каталог: ноль элементов, но не nil.
	if err := Mkdir(c, "", "empty"); err != nil {
		t.Fatal(err)
	}
	empty, err := List(context.Background(), c, home+"/empty")
	if err != nil || empty.Entries == nil || len(empty.Entries) != 0 {
		t.Fatalf("пустой каталог = %+v, %v", empty, err)
	}
}

func TestListMissingDir(t *testing.T) {
	c := newClient(t, t.TempDir())
	_, err := List(context.Background(), c, "/definitely/no/such/dir")
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("хотели «нет каталога», получили: %v", err)
	}
}

func TestListCanceledBeforeCall(t *testing.T) {
	c := newClient(t, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := List(ctx, c, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("хотели отмену, получили: %v", err)
	}
}

func TestListNilContextAndNilClient(t *testing.T) {
	c := newClient(t, t.TempDir())
	if _, err := List(nil, c, ""); err != nil {
		t.Fatalf("List с nil-контекстом не должен падать: %v", err)
	}
	if err := Mkdir(nil, "", "x"); err == nil {
		t.Fatal("Mkdir с nil-клиентом должен вернуть ошибку")
	}
}

func TestListSymlinkKindAndRemoveSymlink(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "target.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "target.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Skipf("символические ссылки недоступны: %v", err)
	}
	c := newClient(t, root)
	l, err := List(context.Background(), c, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if e := entryByName(t, l, "link.txt"); e.Kind != KindLink {
		t.Fatalf("link.txt имеет тип %q, хочу %q", e.Kind, KindLink)
	}
	// Ссылка удаляется как ссылка, цель остаётся.
	if err := Remove(c, "", "link.txt"); err != nil {
		t.Fatalf("Remove ссылки: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "target.txt")); err != nil {
		t.Fatalf("цель ссылки удалена: %v", err)
	}
}

func TestMkdir(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)

	if err := Mkdir(c, "", "Новая папка"); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(root, "Новая папка")); err != nil || !fi.IsDir() {
		t.Fatalf("папка не создана: %v", err)
	}
	// Повтор — отказ, элемент не тронут.
	err := Mkdir(c, "", "Новая папка")
	if err == nil || !strings.Contains(err.Error(), "уже занято") {
		t.Fatalf("повторный Mkdir не отклонён: %v", err)
	}
	// Имя занято файлом.
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = Mkdir(c, "", "file.txt")
	if err == nil || !strings.Contains(err.Error(), "уже занято") {
		t.Fatalf("Mkdir поверх файла не отклонён: %v", err)
	}
	// Опасные имена.
	for _, bad := range []string{"", ".", "..", "a/b", "/x", "a" + string(rune(0)) + "b"} {
		if err := Mkdir(c, "", bad); err == nil {
			t.Fatalf("Mkdir принял опасное имя %q", bad)
		}
	}
	// Родитель не существует — ошибка с исходной причиной.
	err = Mkdir(c, "/definitely/missing", "x")
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Mkdir в несуществующем каталоге: %v", err)
	}
}

func TestRename(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("old.txt", "старое содержимое")
	write("other.txt", "чужое содержимое")

	if err := Rename(c, "", "old.txt", "новое имя.txt"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "old.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("старый файл остался: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(root, "новое имя.txt")); err != nil || string(b) != "старое содержимое" {
		t.Fatalf("новый файл не совпал: %v %q", err, b)
	}

	// Перезапись запрещена, цель не тронута.
	err := Rename(c, "", "новое имя.txt", "other.txt")
	if err == nil || !strings.Contains(err.Error(), "уже занято") {
		t.Fatalf("перезапись при rename не отклонена: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(root, "other.txt")); err != nil || string(b) != "чужое содержимое" {
		t.Fatalf("чужой файл изменился: %v %q", err, b)
	}

	// Несуществующий исходник.
	err = Rename(c, "", "ghost.txt", "x.txt")
	if err == nil || !strings.Contains(err.Error(), "не найден") {
		t.Fatalf("rename отсутствующего не отклонён: %v", err)
	}
	// Опасные имена в обе стороны.
	for _, pair := range [][2]string{{"other.txt", ".."}, {"other.txt", "a/b"}, {"../escape", "x"}, {"other.txt", ""}} {
		if err := Rename(c, "", pair[0], pair[1]); err == nil {
			t.Fatalf("Rename принял %q -> %q", pair[0], pair[1])
		}
		if _, err := os.Stat(filepath.Join(root, "other.txt")); err != nil {
			t.Fatalf("other.txt пропал после отказа: %v", err)
		}
	}
	// Папки тоже переименовываются.
	if err := os.Mkdir(filepath.Join(root, "dir1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Rename(c, "", "dir1", "dir2"); err != nil {
		t.Fatalf("Rename папки: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(root, "dir2")); err != nil || !fi.IsDir() {
		t.Fatalf("dir2 не появилась: %v", err)
	}
}

func TestRemove(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Remove(c, "", "f.txt"); err != nil {
		t.Fatalf("Remove файла: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "f.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("файл не удалён: %v", err)
	}

	if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Remove(c, "", "empty"); err != nil {
		t.Fatalf("Remove пустой папки: %v", err)
	}

	if err := os.Mkdir(filepath.Join(root, "full"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "full", "child.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Remove(c, "", "full")
	if err == nil || !strings.Contains(err.Error(), "не пуста") {
		t.Fatalf("удаление непустой папки не отклонено: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "full", "child.txt")); err != nil {
		t.Fatalf("рекурсия всё-таки случилась: %v", err)
	}

	err = Remove(c, "", "ghost")
	if err == nil || !strings.Contains(err.Error(), "не найден") {
		t.Fatalf("удаление отсутствующего не отклонено: %v", err)
	}
	for _, bad := range []string{"", ".", "..", "a/b"} {
		if err := Remove(c, "", bad); err == nil {
			t.Fatalf("Remove принял опасное имя %q", bad)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "full")); err != nil {
		t.Fatalf("непустая папка пострадала: %v", err)
	}
}

func TestTransferRoundTrip(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	localDir := t.TempDir()

	payload := testPayload(3<<20 + 12345) // больше трёх блоков и без кратности
	src := filepath.Join(localDir, "payload.bin")
	if err := os.WriteFile(src, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	up := &progressLog{}
	if err := Upload(context.Background(), c, "", src, up.cb); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	up.check(t, int64(len(payload)))
	got, err := os.ReadFile(filepath.Join(root, "payload.bin"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("на сервере не тот файл: %v (байт: %d)", err, len(got))
	}

	// Перезапись на сервере запрещена.
	err = Upload(context.Background(), c, "", src, nil)
	if err == nil || !strings.Contains(err.Error(), "уже есть") {
		t.Fatalf("повторная загрузка не отклонена: %v", err)
	}

	dst := filepath.Join(localDir, "downloaded.bin")
	down := &progressLog{}
	if err := Download(context.Background(), c, "", "payload.bin", dst, down.cb); err != nil {
		t.Fatalf("Download: %v", err)
	}
	down.check(t, int64(len(payload)))
	got, err = os.ReadFile(dst)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("локальный файл не совпал: %v (байт: %d)", err, len(got))
	}

	// Перезапись локального файла запрещена.
	err = Download(context.Background(), c, "", "payload.bin", dst, nil)
	if err == nil || !strings.Contains(err.Error(), "уже занят") {
		t.Fatalf("повторное скачивание не отклонено: %v", err)
	}
}

func TestTransferEmptyFile(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	src := filepath.Join(t.TempDir(), "empty.bin")
	if err := os.WriteFile(src, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	up := &progressLog{}
	if err := Upload(context.Background(), c, "", src, up.cb); err != nil {
		t.Fatalf("Upload пустого файла: %v", err)
	}
	if len(up.calls) != 1 || up.calls[0] != [2]int64{0, 0} {
		t.Fatalf("прогресс пустой загрузки = %v", up.calls)
	}
	dst := filepath.Join(t.TempDir(), "empty-dl.bin")
	down := &progressLog{}
	if err := Download(context.Background(), c, "", "empty.bin", dst, down.cb); err != nil {
		t.Fatalf("Download пустого файла: %v", err)
	}
	if fi, err := os.Stat(dst); err != nil || fi.Size() != 0 {
		t.Fatalf("скачанный пустой файл: %v", err)
	}
}

func TestTransferRefuses(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "ok.bin"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Локальная папка вместо файла.
	err := Upload(context.Background(), c, "", root, nil)
	if err == nil || !strings.Contains(err.Error(), "только обычные файлы") {
		t.Fatalf("загрузка папки не отклонена: %v", err)
	}
	// Файла нет на сервере.
	err = Download(context.Background(), c, "", "nope.bin", filepath.Join(localDir, "x.bin"), nil)
	if err == nil || !strings.Contains(err.Error(), "не найден") {
		t.Fatalf("скачивание отсутствующего не отклонено: %v", err)
	}
	// Скачивание папки.
	if err := Mkdir(c, "", "dir"); err != nil {
		t.Fatal(err)
	}
	err = Download(context.Background(), c, "", "dir", filepath.Join(localDir, "y.bin"), nil)
	if err == nil || !strings.Contains(err.Error(), "папка") {
		t.Fatalf("скачивание папки не отклонено: %v", err)
	}
	// Локальный каталог назначения не существует.
	err = Download(context.Background(), c, "", "ok.bin", filepath.Join(localDir, "nosuch", "z.bin"), nil)
	if err == nil {
		t.Fatal("скачивание в несуществующий каталог прошло зря")
	}
	if _, err := os.Stat(filepath.Join(localDir, "z.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("что-то создано по пути назначения: %v", err)
	}
}

func TestUploadCancelRemovesPartial(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	src := filepath.Join(t.TempDir(), "big.bin")
	if err := os.WriteFile(src, testPayload(6<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	err := Upload(ctx, c, "", src, func(done, total int64) {
		calls++
		if done > 0 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("хотели отмену, получили: %v", err)
	}
	if calls < 2 {
		t.Fatalf("прогресс вызван %d раз — отмена не успела сработать в потоке", calls)
	}
	if _, err := os.Stat(filepath.Join(root, "big.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("неполный файл остался на сервере: %v", err)
	}
}

func TestDownloadCancelRemovesPartial(t *testing.T) {
	root := t.TempDir()
	c := newClient(t, root)
	if err := os.WriteFile(filepath.Join(root, "big.bin"), testPayload(6<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "big.bin")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := Download(ctx, c, "", "big.bin", dst, func(done, total int64) {
		if done > 0 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("хотели отмену, получили: %v", err)
	}
	if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("неполный локальный файл остался: %v", err)
	}
}

func TestCheckName(t *testing.T) {
	bad := []string{"", ".", "..", "a/b", "/x", "x/", `..\other`, "broken\xffname", "a\x00b", "\x00"}
	for _, name := range bad {
		if err := checkName(name); err == nil {
			t.Errorf("checkName принял %q", name)
		}
	}
	good := []string{"a", "...", "..hidden", "файл тест.txt", "с пробелами"}
	for _, name := range good {
		if err := checkName(name); err != nil {
			t.Errorf("checkName отклонил %q: %v", name, err)
		}
	}
}

func TestKindOf(t *testing.T) {
	cases := []struct {
		mode os.FileMode
		want string
	}{
		{os.ModeDir | 0o755, KindDir},
		{0o644, KindFile},
		{os.ModeSymlink | 0o777, KindLink},
		{os.ModeSymlink | os.ModeDir | 0o755, KindLink},
		{os.ModeSocket | 0o777, KindOther},
		{os.ModeDevice | 0o644, KindOther},
		{os.ModeNamedPipe | 0o666, KindOther},
	}
	for _, tc := range cases {
		if got := kindOf(tc.mode); got != tc.want {
			t.Errorf("kindOf(%v) = %q, хочу %q", tc.mode, got, tc.want)
		}
	}
}

func TestPermString(t *testing.T) {
	cases := []struct {
		mode os.FileMode
		want string
	}{
		{0o644, "rw-r--r--"},
		{0o755, "rwxr-xr-x"},
		{0o600, "rw-------"},
		{0o777, "rwxrwxrwx"},
		{0, "---------"},
		{os.ModeDir | 0o750, "rwxr-x---"},
		{os.ModeSymlink | 0o777, "rwxrwxrwx"},
	}
	for _, tc := range cases {
		if got := permString(tc.mode); got != tc.want {
			t.Errorf("permString(%v) = %q, хочу %q", tc.mode, got, tc.want)
		}
	}
}

func TestJSONShape(t *testing.T) {
	b, err := json.Marshal(Listing{
		Path: "/home/u",
		Entries: []Entry{{
			Name:  "a.txt",
			Kind:  KindFile,
			Size:  12,
			Mtime: 1700000000,
			Mode:  "rw-r--r--",
			Owner: "1000:1000",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"path":"/home/u","entries":[` +
		`{"name":"a.txt","kind":"file","size":12,"mtime":1700000000,` +
		`"mode":"rw-r--r--","owner":"1000:1000"}]}`
	if string(b) != want {
		t.Fatalf("JSON = %s, хочу %s", b, want)
	}
}

func validOwner(owner string) bool {
	uid, gid, ok := strings.Cut(owner, ":")
	if !ok {
		return false
	}
	_, errUID := strconv.Atoi(uid)
	_, errGID := strconv.Atoi(gid)
	return errUID == nil && errGID == nil
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
