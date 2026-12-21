package sshterm

// Тесты транспорта SFTP-канала: kill имитирует обрыв соединения (чтения —
// io.EOF, записи — ошибка), активность байтов отмечается для таймаута
// простоя, Close отмечает остановку транспорта и — документируется граница
// x/crypto — уже заблокированное чтение локальный kill не освобождает.
// Ожидания без sleep: пузырь testing/synctest останавливает время, пока все
// горутины не заблокируются.

import (
	"errors"
	"io"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// pipeMocks — управляемые внутренние трубы: считают обращения и умеют
// блокировать чтение, как канал SSH без ответа peer.
type pipeMocks struct {
	mu      sync.Mutex
	reads   int
	writes  int
	closed  bool
	block   chan struct{}
	entered chan struct{}
}

func (m *pipeMocks) Read(p []byte) (int, error) {
	m.mu.Lock()
	m.reads++
	block, entered := m.block, m.entered
	m.mu.Unlock()
	if block != nil {
		if entered != nil {
			select {
			case entered <- struct{}{}:
			default:
			}
		}
		<-block
	}
	return copy(p, "data"), nil
}

func (m *pipeMocks) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.writes++
	return len(p), nil
}

func (m *pipeMocks) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

func (m *pipeMocks) counts() (reads, writes int, closed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reads, m.writes, m.closed
}

func newTestPipe() (*sftpPipe, *pipeMocks) {
	m := &pipeMocks{}
	return &sftpPipe{read: m, write: m, done: make(chan struct{})}, m
}

// Байты идут в обе стороны, активность отмечается временем каждого байта;
// до первого байта её нет — нулевое время, а не начало эпохи.
func TestSftpPipeTracksActivity(t *testing.T) {
	p, m := newTestPipe()
	if !p.active().IsZero() {
		t.Fatalf("до первого байта активность должна быть нулевым временем, получили %v", p.active())
	}
	buf := make([]byte, 8)
	if _, err := p.Read(buf); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if _, err := p.Write([]byte("x")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if p.active().IsZero() || time.Since(p.active()) > time.Second {
		t.Fatalf("активность не отмечена или устарела: %v", p.active())
	}
	if reads, writes, _ := m.counts(); reads != 1 || writes != 1 {
		t.Fatalf("обращений к трубам: reads=%d writes=%d, хочу 1 и 1", reads, writes)
	}
}

// Kill — «обрыв соединения» для pkg/sftp: чтения дают io.EOF, записи и
// Close — ошибку; сами трубы SSH не тронуты, канал закрывает SFTPClient.Kill.
// Транспорт считается остановленным только когда pkg/sftp закрыл его сам.
func TestSftpPipeKillSimulatesConnectionLoss(t *testing.T) {
	p, m := newTestPipe()
	p.kill()
	p.kill() // идемпотентно
	if p.finished() {
		t.Fatal("до Close pkg/sftp транспорт не остановлен")
	}

	buf := make([]byte, 8)
	if _, err := p.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("Read после kill: %v, хочу io.EOF", err)
	}
	if _, err := p.Write([]byte("x")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("Write после kill: %v, хочу io.ErrClosedPipe", err)
	}
	if err := p.Close(); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("Close после kill: %v, хочу io.ErrClosedPipe", err)
	}
	if err := p.Close(); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("повторный Close: %v, хочу io.ErrClosedPipe", err)
	}
	if !p.finished() {
		t.Fatal("после Close pkg/sftp транспорт должен считаться остановленным")
	}
	if reads, writes, closed := m.counts(); reads != 0 || writes != 0 || closed {
		t.Fatalf("kill тронул транспорт: reads=%d writes=%d closed=%v", reads, writes, closed)
	}
}

// Close без kill закрывает сторону записи транспорта и тоже отмечает
// остановку — ровно один раз.
func TestSftpPipeCloseMarksTransportStopped(t *testing.T) {
	p, m := newTestPipe()
	if p.finished() {
		t.Fatal("открытый транспорт не может быть остановленным")
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	_ = p.Close() // повторный вызов транспорт не трогает
	if !p.finished() {
		t.Fatal("после Close транспорт должен считаться остановленным")
	}
	if _, _, closed := m.counts(); !closed {
		t.Fatal("сторона записи транспорта не закрыта")
	}
}

// Граница библиотек: чтение, уже вошедшее в канал SSH, локальный kill не
// освобождает — освободит его только ответ peer или закрытие соединения.
// Поэтому файловая очередь обязана брошенную операцию не ждать, а считать
// зависшей.
func TestSftpPipeKillDoesNotUnblockEnteredRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &pipeMocks{block: make(chan struct{}), entered: make(chan struct{}, 1)}
		p := &sftpPipe{read: m, write: m, done: make(chan struct{})}

		done := make(chan error, 1)
		go func() {
			_, err := p.Read(make([]byte, 8))
			done <- err
		}()
		synctest.Wait() // чтение определённо внутри «канала SSH»
		select {
		case <-m.entered:
		default:
			t.Fatal("чтение не вошло в транспорт")
		}

		p.kill()
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("kill разблокировал зависшее чтение: %v", err)
		default:
		}

		// «Оживление сети»: чтение проходит и возвращает данные.
		close(m.block)
		synctest.Wait()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("после оживления чтение вернуло ошибку: %v", err)
			}
		default:
			t.Fatal("оживление не освободило чтение")
		}
	})
}
