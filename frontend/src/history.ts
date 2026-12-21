import type { Terminal } from '@xterm/xterm';

// Never carry a remote parser's pending escape sequences, mouse modes or
// alternate screen into a new SSH session. Replay only rendered normal text.
export function history(term: Terminal) {
  const buffer = term.buffer.normal;
  const rows: string[] = [];
  let length = 0;
  for (let i = buffer.length - 1; i >= 0 && rows.length < 2000 && length < 1_000_000; --i) {
    const line = buffer.getLine(i)?.translateToString(true) ?? '';
    if (!rows.length && !line) continue;
    const text = line.replace(/[\x00-\x1f\x7f-\x9f]/g, '');
    rows.push(text);
    length += text.length;
  }
  return rows.reverse().join('\r\n') + '\r\n\x1b[90m──── Новый сеанс ────\x1b[0m\r\n';
}

export function elapsed(start: number) {
  const seconds = Math.max(0, Math.floor((Date.now() - start) / 1000));
  return [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
    .map(n => String(n).padStart(2, '0')).join(':');
}
