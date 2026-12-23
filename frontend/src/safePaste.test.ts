import { test } from 'node:test';
import assert from 'node:assert/strict';
import { cleanPaste, inspectPaste } from './safePaste.ts';

test('простая вставка не изменяет пробелы и обычный Unicode', () => {
  for (const text of ['date', '  echo Привет  ', '日本語', '🙂']) {
    assert.equal(inspectPaste(text, false).preview, false);
    assert.equal(cleanPaste(text), text);
  }
  assert.equal(inspectPaste('', false).allowed, false);
});

test('все формы перевода строки и табуляция требуют предпросмотра', () => {
  for (const ending of ['\r', '\n', '\r\n']) {
    assert.equal(inspectPaste('pwd' + ending, true).trailing, true);
    const result = inspectPaste(`pwd${ending}date`, false);
    assert.ok(result.preview && result.allowed && !result.trailing);
  }
  assert.equal(inspectPaste('pwd\t', true).preview, true);
});

test('невидимые символы и управляющие последовательности нельзя отправить подтверждением', () => {
  for (const symbol of ['\0', '\x03', '\b', '\x1b', '\x7f', '\x85', '\x9b', '\u034f', '\u200b', '\u2028', '\u202e', '\u2066', '\ufeff']) {
    const sample = `one${symbol}two${symbol}\n`;
    const result = inspectPaste(sample, true);
    assert.ok(result.preview && !result.allowed && result.blocked.startsWith('U+'));
    assert.equal(cleanPaste(sample), 'onetwo\n');
  }
  assert.equal(inspectPaste('a\x1b[201~b', true).allowed, false);
});

test('ограничение в байтах учитывает UTF-8, нормализацию CRLF и bracketed paste', () => {
  const limit = 1024 * 1024;
  const text = 'я'.repeat(limit / 2);
  assert.equal(inspectPaste(text, false).allowed, true);
  assert.equal(inspectPaste(text + 'a', false).tooLarge, true);
  assert.equal(inspectPaste(text, true).tooLarge, true);
  assert.equal(inspectPaste(text.slice(6), true).allowed, true);
  assert.equal(inspectPaste('\r\n'.repeat(limit), false).allowed, true);
});
