const encoder = new TextEncoder();
const maxInput = 1024 * 1024;
// TAB и переводы строк допустимы только с подтверждением. Остальные управляющие
// символы (включая ESC), смену направления текста и скрытые разделители убирает
// сам пользователь. В частности, ESC не может закрыть bracketed paste досрочно.
const unsafe = /[\x00-\x08\x0b\x0c\x0e-\x1f\x7f-\x9f\p{Cf}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}]/u;
const removable = new RegExp(unsafe.source, 'gu');

export function cleanPaste(text: string) {
  return text.replace(removable, '');
}

export function inspectPaste(text: string, bracketed: boolean) {
  // xterm заменяет CRLF и LF на CR и при необходимости добавляет две рамки по 6 байт.
  const normalized = text.replace(/\r?\n/g, '\r');
  const tooLarge = normalized.length > maxInput ||
    encoder.encode(normalized).length + (bracketed ? 12 : 0) > maxInput;
  const first = normalized.match(unsafe)?.[0].codePointAt(0);
  const blocked = first === undefined ? '' : 'U+' + first.toString(16).toUpperCase().padStart(4, '0');
  const multiline = normalized.includes('\r');
  const trailing = normalized.endsWith('\r');
  const tab = normalized.includes('\t');
  return {
    allowed: !!text && !blocked && !tooLarge,
    preview: multiline || tab || !!blocked,
    multiline, trailing, tab, blocked, tooLarge
  };
}
