// Команды менеджера: чистая логика без UI и без svelte/store, поэтому работает
// под Node в модульных тестах. Backend хранит только шаблон. Значения
// параметров и итоговый текст существуют лишь в памяти открытого диалога.
export type Command = { id: number; name: string; folder: string; text: string };

export const nameMax = 80; // кодовых точек — название и папка
export const templateMaxBytes = 8192; // UTF-8 байт — шаблон и итоговый текст
export const argumentMax = 256; // кодовых точек — значение параметра

const encoder = new TextEncoder();

export function utf8Length(text: string): number {
  return encoder.encode(text).length;
}

// Те же классы, что отвергает backend в именах меток окружения: управляющие
// (Cc), format-символы (Cf — bidi-управление, невидимые пробелы, BOM) и
// разделители строк и абзацев (Zl, Zp).
const forbidden = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u;
const lineBreak = /[\r\n\u2028\u2029]/u;
const codePoints = (value: string): number => [...value].length;

export function nameProblem(name: string): string {
  const value = name.trim();
  if (!value) return 'Введите название команды.';
  if (codePoints(value) > nameMax) return `Название команды — не больше ${nameMax} символов.`;
  if (forbidden.test(value)) return 'Название команды не должно содержать управляющих и невидимых символов.';
  return '';
}

// Папка простая, в один уровень: пустая — команда без папки.
export function folderProblem(folder: string): string {
  const value = folder.trim();
  if (!value) return '';
  if (codePoints(value) > nameMax) return `Папка — не больше ${nameMax} символов.`;
  if (forbidden.test(value)) return 'Папка не должна содержать управляющих и невидимых символов.';
  return '';
}

export function templateProblem(text: string): string {
  if (!text.trim()) return 'Введите шаблон команды.';
  if (lineBreak.test(text)) {
    return 'Шаблон должен быть одной строкой: переводы строки и завершающий Enter не допускаются.';
  }
  if (forbidden.test(text)) return 'Шаблон не должен содержать управляющих и невидимых символов.';
  if (utf8Length(text) > templateMaxBytes) return `Шаблон — не больше ${templateMaxBytes} байт в UTF-8.`;
  return segments(text).problem;
}

export type Segment = { text: string; parameter: boolean };
export type Template = { segments: Segment[]; problem: string };

// Имя параметра — как идентификатор: буквы (включая кириллицу), цифры и _,
// начинается с буквы или _.
const parameterName = /^[\p{L}_][\p{L}\p{Nd}_]*$/u;
const shown = (name: string): string => name.length > 24 ? `${name.slice(0, 24)}…` : name;

// Шаблон — литеральный текст и параметры {{имя}}. Одиночные фигурные скобки
// (brace expansion, ${var}, awk) — обычный текст; «}}» без «{{» тоже текст.
// При ошибке синтаксиса segments пуст: показывать нечего, шаблон правят.
export function segments(text: string): Template {
  const result: Segment[] = [];
  let at = 0;
  while (at < text.length) {
    const open = text.indexOf('{{', at);
    if (open < 0) break;
    const close = text.indexOf('}}', open + 2);
    if (close < 0) return { segments: [], problem: 'Параметр не закрыт: после «{{» не хватает «}}».' };
    const name = text.slice(open + 2, close).trim();
    if (!name) return { segments: [], problem: 'Пустой параметр {{}}: укажите имя, например {{host}}.' };
    if (!parameterName.test(name)) {
      return { segments: [], problem: `Недопустимое имя параметра «${shown(name)}»: буквы, цифры и _, начиная с буквы.` };
    }
    if (open > at) result.push({ text: text.slice(at, open), parameter: false });
    result.push({ text: name, parameter: true });
    at = close + 2;
  }
  if (at < text.length) result.push({ text: text.slice(at), parameter: false });
  return { segments: result, problem: '' };
}

// Имена параметров в порядке первого появления, без повторов.
export function parameters(text: string): string[] {
  const names: string[] = [];
  for (const { text: name, parameter } of segments(text).segments) {
    if (parameter && !names.includes(name)) names.push(name);
  }
  return names;
}

// Значение параметра — простое: буквы (включая кириллицу), цифры и . _ / : - @.
// Пробелы, кавычки, $ ; | & и прочие символы оболочки не проходят, поэтому
// подстановка не может разбить команду на части или добавить в неё своё.
const simpleArgument = /^[\p{L}\p{Nd}._/:\-@]+$/u;

// Причина отказа — окончание фразы «Параметр «имя»: …», либо ''.
export function argumentProblem(value: string): string {
  if (!value) return 'введите значение';
  if (codePoints(value) > argumentMax) return `не больше ${argumentMax} символов`;
  if (!simpleArgument.test(value)) return 'допустимы буквы, цифры и . _ / : - @, без пробелов';
  return '';
}

// Объект без прототипа: имена вроде toString или __proto__ остаются обычными ключами.
export function emptyValues(names: readonly string[]): Record<string, string> {
  const values: Record<string, string> = Object.create(null);
  for (const name of names) values[name] = '';
  return values;
}

export type Part = { text: string; value: boolean };
export type Filled = { parts: Part[]; text: string; problem: string; invalid: string[] };

function own(values: Readonly<Record<string, string>>, name: string): string {
  const value = Object.prototype.hasOwnProperty.call(values, name) ? values[name] : '';
  return typeof value === 'string' ? value : '';
}

// Подстановка: каждое {{имя}} заменяется значением как есть, без разбора.
// В parts помечено, что вставлено (value), а что осталось параметром. problem —
// первая причина не отправлять текст; пока она есть, text пуст.
export function fill(text: string, values: Readonly<Record<string, string>>): Filled {
  const template = segments(text);
  if (template.problem) {
    return { parts: [{ text, value: false }], text: '',
      problem: `Шаблон содержит ошибку: ${template.problem}`, invalid: [] };
  }
  const parts: Part[] = [];
  const invalid: string[] = [];
  let result = '', problem = '';
  for (const { text: name, parameter } of template.segments) {
    if (!parameter) {
      parts.push({ text: name, value: false });
      result += name;
      continue;
    }
    const value = own(values, name);
    const issue = argumentProblem(value);
    if (!issue) {
      parts.push({ text: value, value: true });
      result += value;
    } else {
      // Незаполненный параметр остаётся в тексте как {{имя}}.
      parts.push({ text: `{{${name}}}`, value: false });
      if (!problem) problem = `Параметр «${name}»: ${issue}.`;
      if (!invalid.includes(name)) invalid.push(name);
    }
  }
  if (!problem && utf8Length(result) > templateMaxBytes) {
    problem = `Итоговый текст — не больше ${templateMaxBytes} байт в UTF-8.`;
  }
  return { parts, text: problem ? '' : result, problem, invalid };
}

export function blank(): Command {
  return { id: 0, name: '', folder: '', text: '' };
}

// Пустая папка — команда без папки. Поля может не быть в ответе backend.
export function folderOf(command: Command): string {
  return typeof command.folder === 'string' ? command.folder.trim() : '';
}

// Поля к сохранению: название и папка обрезаются, шаблон остаётся как введён —
// пробел в команде может быть значим (echo a\ ).
export function normalize(command: Command): Command {
  return { id: command.id, name: command.name.trim(), folder: folderOf(command), text: command.text };
}

// Первая проблема сохраняемой команды или ''.
export function commandProblem(command: Command): string {
  return nameProblem(command.name) || folderProblem(command.folder) || templateProblem(command.text);
}

// Без учёта регистра; при равенстве — по кодам, чтобы порядок не зависел
// от порядка строк в ответе backend.
function compare(a: string, b: string): number {
  const x = a.toLowerCase(), y = b.toLowerCase();
  return x < y ? -1 : x > y ? 1 : a < b ? -1 : a > b ? 1 : 0;
}

const haystack = (command: Command): string => `${command.name} ${folderOf(command)} ${command.text}`.toLowerCase();

export function matches(command: Command, query: string): boolean {
  const search = query.trim().toLowerCase();
  return !search || haystack(command).includes(search);
}

export type CommandGroup = { folder: string; items: Command[] };

// Группы по папке для списка: папки по алфавиту, «Без папки» (folder '') — в
// конце; внутри группы команды по названию. Входной список не меняется.
export function groupCommands(commands: readonly Command[], query = ''): CommandGroup[] {
  const groups = new Map<string, Command[]>();
  for (const command of commands) {
    if (!matches(command, query)) continue;
    const folder = folderOf(command);
    const items = groups.get(folder);
    if (items) items.push(command);
    else groups.set(folder, [command]);
  }
  const byName = (a: Command, b: Command): number => compare(a.name, b.name) || a.id - b.id;
  const named = [...groups].filter(([folder]) => folder !== '').sort(([a], [b]) => compare(a, b));
  const root = groups.get('');
  const order = root ? [...named, ['', root] as [string, Command[]]] : named;
  return order.map(([folder, items]) => ({ folder, items: [...items].sort(byName) }));
}

// Существующие названия папок — подсказки для поля.
export function folderNames(commands: readonly Command[]): string[] {
  return [...new Set(commands.map(folderOf).filter(folder => folder !== ''))].sort(compare);
}

// Ошибка backend показывается как есть; недоступный runtime — общим текстом.
export function errorText(e: unknown): string {
  return e instanceof Error && e.name !== 'TypeError' ? e.message : 'Хранилище команд недоступно.';
}
