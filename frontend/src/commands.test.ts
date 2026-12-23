// Автотесты чистой логики менеджера команд: правила полей, синтаксис {{имя}},
// безопасная подстановка, список и контракт RPC коллекции.
import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
import {
  argumentMax, argumentProblem, blank, commandProblem, emptyValues, errorText, fill, folderNames, folderOf, folderProblem,
  groupCommands, matches, nameMax, nameProblem, normalize, parameters, segments, templateMaxBytes, templateProblem,
  utf8Length, type Command
} from './commands.ts';
import { collection } from './collections.ts';

// Подменяем только runtime Wails: проверяем метод, полезную нагрузку и ответ RPC.
const world = globalThis as typeof globalThis & {
  __collectionCalls?: unknown[][]; __collectionStub?: { items?: unknown[]; error?: string };
};
registerHooks({
  resolve(specifier, context, next) {
    if (specifier !== '/wails/runtime.js') return next(specifier, context);
    const source = `export const Call = { ByName: (method, request) => {
      (globalThis.__collectionCalls ??= []).push([method, request]);
      const stub = globalThis.__collectionStub;
      if (stub?.error) throw new Error(stub.error);
      return { items: stub?.items ?? [], savedId: request.action === 'save' ? 42 : undefined };
    } };`;
    return { url: `data:text/javascript,${encodeURIComponent(source)}`, shortCircuit: true };
  }
});

const command = (id: number, name: string, folder = '', text = 'ls'): Command => ({ id, name, folder, text });
const tooLong = `Шаблон — не больше ${templateMaxBytes} байт в UTF-8.`;

// Любая запись во входные данные превращается в TypeError.
function deepFreeze<T>(value: T): T {
  if (value !== null && typeof value === 'object') {
    for (const key of Reflect.ownKeys(value)) deepFreeze((value as Record<PropertyKey, unknown>)[key]);
    Object.freeze(value);
  }
  return value;
}

describe('поля команды', () => {
  it('название: 1–80 кодовых точек после trim, без управляющих и невидимых', () => {
    assert.equal(nameMax, 80);
    assert.equal(nameProblem('Проверка диска'), '');
    assert.equal(nameProblem('  Проверка диска  '), '');
    assert.equal(nameProblem('a'.repeat(80)), '');
    // Эмодзи — одна кодовая точка и две UTF-16 единицы: считаем кодовые точки.
    assert.equal(nameProblem('👍'.repeat(80)), '');
    assert.equal(nameProblem(''), 'Введите название команды.');
    assert.equal(nameProblem(' \t '), 'Введите название команды.');
    assert.equal(nameProblem('a'.repeat(81)), 'Название команды — не больше 80 символов.');
    assert.equal(nameProblem('👍'.repeat(81)), 'Название команды — не больше 80 символов.');
    for (const bad of ['a\tb', 'a\nb', '\u0001', 'a\u007fb', 'a\u0085b', 'PROD\u202E', '\u200EPROD', 'a\u200Db',
      'a\u200Bb', 'a\uFEFFb', 'a\u2028b', 'a\u2066b']) {
      assert.equal(nameProblem(bad), 'Название команды не должно содержать управляющих и невидимых символов.', JSON.stringify(bad));
    }
    // Края обрабатывает trim: BOM в конце убирается, NEL (Cc) остаётся и отвергается.
    assert.equal(nameProblem('a\uFEFF'), '');
    assert.match(nameProblem('\u0085a'), /управляющих/);
  });

  it('папка: те же границы, пустая папка разрешена', () => {
    assert.equal(folderProblem(''), '');
    assert.equal(folderProblem('   '), '');
    assert.equal(folderProblem(' Docker '), '');
    assert.equal(folderProblem('a'.repeat(80)), '');
    assert.equal(folderProblem('a'.repeat(81)), 'Папка — не больше 80 символов.');
    assert.equal(folderProblem('a\tb'), 'Папка не должна содержать управляющих и невидимых символов.');
  });

  it('шаблон: одна строка без управляющих и невидимых символов', () => {
    assert.equal(templateProblem('ls -la'), '');
    assert.equal(templateProblem('  df -h {{точка}}  '), ''); // шаблон не обрезается
    assert.equal(templateProblem(''), 'Введите шаблон команды.');
    assert.equal(templateProblem(' \t '), 'Введите шаблон команды.');
    const oneLine = 'Шаблон должен быть одной строкой: переводы строки и завершающий Enter не допускаются.';
    for (const bad of ['ls\n', 'ls\r\n', 'ls\r', 'cd /tmp\nls', 'a\u2028b', 'a\u2029b']) {
      assert.equal(templateProblem(bad), oneLine, JSON.stringify(bad));
    }
    const control = 'Шаблон не должен содержать управляющих и невидимых символов.';
    for (const bad of ['ls\t-l', '\u0001', 'a\u007fb', 'a\u0085b', 'ls \u001b[31m', 'echo \u202E', 'a\u200Bb',
      'a\uFEFFb', 'a\u2066b']) {
      assert.equal(templateProblem(bad), control, JSON.stringify(bad));
    }
  });

  it('шаблон: до 8192 UTF-8 байт, а не символов', () => {
    assert.equal(templateMaxBytes, 8192);
    assert.equal(utf8Length('д'), 2);
    assert.equal(utf8Length('😀'), 4);
    assert.equal(templateProblem('a'.repeat(8192)), '');
    assert.equal(templateProblem('a'.repeat(8193)), tooLong);
    // 4097 символов «д» — всего 8194 байта, хотя символов далеко до предела.
    assert.equal(templateProblem('д'.repeat(4096)), '');
    assert.equal(templateProblem('д'.repeat(4097)), tooLong);
    assert.equal(templateProblem('😀'.repeat(2048)), '');
    assert.equal(templateProblem('😀'.repeat(2049)), tooLong);
  });

  it('normalize обрезает название и папку, шаблон оставляет как введён; commandProblem называет первую проблему', () => {
    assert.deepEqual(normalize({ id: 3, name: '  Логи  ', folder: ' Docker ', text: ' docker logs ' }),
      { id: 3, name: 'Логи', folder: 'Docker', text: ' docker logs ' });
    assert.deepEqual(normalize({ id: 0, name: 'x', text: 'ls' } as Command), { id: 0, name: 'x', folder: '', text: 'ls' });
    assert.deepEqual(blank(), { id: 0, name: '', folder: '', text: '' });
    assert.equal(commandProblem(blank()), 'Введите название команды.');
    assert.equal(commandProblem({ ...blank(), name: 'x' }), 'Введите шаблон команды.');
    assert.equal(commandProblem({ ...blank(), name: 'x', text: 'ls\n' }), 'Шаблон должен быть одной строкой: переводы строки и завершающий Enter не допускаются.');
    assert.equal(commandProblem({ ...blank(), name: 'x', folder: 'a'.repeat(81), text: 'ls {{' }),
      'Папка — не больше 80 символов.');
    assert.equal(commandProblem(command(1, 'x', 'f', 'ls')), '');
  });
});

describe('синтаксис {{имя}}', () => {
  it('текст без параметров — один литерал; параметры чередуются с текстом', () => {
    const plain = (text: string) => [{ text, parameter: false }];
    assert.deepEqual(segments(''), { segments: [], problem: '' });
    assert.deepEqual(segments('ls -la'), { segments: plain('ls -la'), problem: '' });
    assert.deepEqual(segments('docker logs --tail {{n}} {{name}}'), { segments: [
      { text: 'docker logs --tail ', parameter: false }, { text: 'n', parameter: true },
      { text: ' ', parameter: false }, { text: 'name', parameter: true }], problem: '' });
    assert.deepEqual(segments('{{a}}'), { segments: [{ text: 'a', parameter: true }], problem: '' });
    assert.deepEqual(segments('{{a}}{{b}}'), { segments: [{ text: 'a', parameter: true }, { text: 'b', parameter: true }],
      problem: '' });
    // «}}» после параметра — обычный текст.
    assert.deepEqual(segments('{{a}}}}'), { segments: [{ text: 'a', parameter: true }, { text: '}}', parameter: false }],
      problem: '' });
  });

  it('одиночные скобки и «}}» без «{{» — обычный текст, а не параметры', () => {
    for (const text of ['scp a host:{b,c}/', 'echo ${HOME}', "awk '{print $1}'", 'jq .a}}b', 'echo }', 'echo {',
      'echo }}}', '{ {a} }', 'echo "{}"']) {
      assert.equal(templateProblem(text), '', text);
      assert.deepEqual(parameters(text), [], text);
    }
    assert.deepEqual(segments('jq .a}}b'), { segments: [{ text: 'jq .a}}b', parameter: false }], problem: '' });
  });

  it('имена: буквы, цифры и _, начиная с буквы; пробелы вокруг имени допустимы; имена в порядке появления без повторов', () => {
    for (const good of ['a', '_x', 'A1_b2', 'имя', 'Точка1', 'host_01']) {
      assert.equal(templateProblem(`{{${good}}}`), '', good);
    }
    assert.deepEqual(segments('{{ a }}'), { segments: [{ text: 'a', parameter: true }], problem: '' });
    assert.deepEqual(segments('{{a_1}}'), { segments: [{ text: 'a_1', parameter: true }], problem: '' });
    assert.deepEqual(parameters('tail {{n}} {{имя}} {{n}} {{имя}}'), ['n', 'имя']);
    assert.deepEqual(parameters('{{Host}} {{host}}'), ['Host', 'host']); // регистр важен
    assert.deepEqual(parameters('ls'), []);
  });

  it('ошибки: не закрыт, пустой, недопустимое имя', () => {
    const unclosed = 'Параметр не закрыт: после «{{» не хватает «}}».';
    for (const bad of ['echo {{n', 'echo {{', '{{n} x', 'a {{b}} {{c']) {
      assert.equal(templateProblem(bad), unclosed, bad);
      assert.deepEqual(segments(bad), { segments: [], problem: unclosed });
    }
    const empty = 'Пустой параметр {{}}: укажите имя, например {{host}}.';
    assert.equal(templateProblem('{{}}'), empty);
    assert.equal(templateProblem('{{   }}'), empty);
    for (const [name, text] of [['1abc', '{{1abc}}'], ['a b', '{{a b}}'], ['a-b', '{{a-b}}'], ['a.b', '{{a.b}}'],
      ['a{{b', '{{a{{b}}}}'], ['{{a', '{{{{a}}}}'], ['$x', '{{$x}}']]) {
      assert.equal(templateProblem(text), `Недопустимое имя параметра «${name}»: буквы, цифры и _, начиная с буквы.`, text);
    }
    // Длинное имя в сообщении обрезается.
    assert.match(templateProblem(`{{${'x'.repeat(30)}-}}`), /«x{24}…»: буквы/);
  });
});

describe('значения параметров', () => {
  it('допускает буквы, цифры и . _ / : - @', () => {
    for (const good of ['a', 'Z', '0', '19', 'web-01', 'web_01', '/var/log/nginx/error.log', 'user@host', '10.0.0.1:8080',
      '2024-01-01', '.', '..', './x', 'x.y.z', 'a-b_c.d/e:f@g', 'лог', 'ЁЖ', 'docker.logs--tail', '@', ':', '-', '_', '/']) {
      assert.equal(argumentProblem(good), '', good);
    }
    // Буквы и цифры — любые Unicode-буквы и десятичные цифры: кириллица проходит.
    assert.equal(argumentProblem('журнал-2024'), '');
  });

  it('отвергает пробелы, кавычки и символы оболочки', () => {
    for (const bad of [' ', 'a b', ' a', 'a ', 'a\tb', 'a\nb', 'a\r', 'a\u00a0b', 'a\u3000b', 'a;b', 'a|b', 'a&b', '$HOME',
      '${HOME}', '`id`', '$(id)', 'a"b', "a'b", 'a\\b', '(a)', 'a>b', 'a<b', 'a*b', 'a?b', '[a]', 'a{b}', 'a{b',
      'a}b', '{a', 'a~b', 'a!b', 'a#b', 'a%b', 'a^b', 'a=b', 'a,b', 'a+b', 'a\u0001b', 'a\u001bb', 'a\u202Eb', '👍', '½', 'Ⅰ',
      'x²', 'a\u0301']) {
      assert.equal(argumentProblem(bad), 'допустимы буквы, цифры и . _ / : - @, без пробелов', JSON.stringify(bad));
    }
    // Диапазон «:-@» в классе не должен пропускать символы между : и @.
    for (const bad of [';', '<', '=', '>', '?', 'a;b', 'a<b', 'a=b', 'a>b', 'a?b']) {
      assert.notEqual(argumentProblem(bad), '', bad);
    }
  });

  it('пустое значение и длиннее 256 кодовых точек', () => {
    assert.equal(argumentMax, 256);
    assert.equal(argumentProblem(''), 'введите значение');
    assert.equal(argumentProblem('a'.repeat(256)), '');
    assert.equal(argumentProblem('a'.repeat(257)), 'не больше 256 символов');
    assert.equal(argumentProblem('д'.repeat(256)), '');
    assert.equal(argumentProblem('д'.repeat(257)), 'не больше 256 символов');
  });
});

describe('подстановка', () => {
  const literal = (text: string) => ({ text, value: false });
  const value = (text: string) => ({ text, value: true });

  it('заменяет каждое вхождение значением как есть, без Enter и лишних ключей', () => {
    assert.deepEqual(fill('ls', {}), { parts: [literal('ls')], text: 'ls', problem: '', invalid: [] });
    assert.deepEqual(fill('', {}), { parts: [], text: '', problem: '', invalid: [] });
    assert.deepEqual(fill('tail -n {{n}} /var/log/{{file}}.log', { n: '200', file: 'nginx' }),
      { parts: [literal('tail -n '), value('200'), literal(' /var/log/'), value('nginx'), literal('.log')],
        text: 'tail -n 200 /var/log/nginx.log', problem: '', invalid: [] });
    assert.equal(fill('cd {{p}} && ls {{p}}', { p: '/tmp' }).text, 'cd /tmp && ls /tmp');
    // Повторное имя берёт одно значение; регистр имён различается.
    assert.equal(fill('{{A}} {{a}}', { a: 'x', A: 'y' }).text, 'y x');
    assert.equal(fill('ls', { a: '-l' }).text, 'ls'); // ключ без параметра игнорируется
    const sent = fill('ls {{a}}', { a: '-l' }).text;
    assert.equal(sent, 'ls -l');
    assert.ok(!/[\r\n]$/.test(sent), 'завершающий Enter не добавляется');
  });

  it('недостающее или недопустимое значение — причина с именем параметра, текст пуст', () => {
    const missing = fill('ls {{a}} {{b}}', { b: 'y' });
    assert.equal(missing.problem, 'Параметр «a»: введите значение.');
    assert.equal(missing.text, '');
    assert.deepEqual(missing.invalid, ['a']);
    assert.deepEqual(missing.parts, [literal('ls '), literal('{{a}}'), literal(' '), value('y')]);
    const invalid = fill('ls {{a}}', { a: 'x;rm -rf' });
    assert.equal(invalid.problem, 'Параметр «a»: допустимы буквы, цифры и . _ / : - @, без пробелов.');
    assert.equal(invalid.text, '');
    assert.deepEqual(invalid.invalid, ['a']);
    assert.equal(fill('{{a}}', { a: 'a'.repeat(257) }).problem, 'Параметр «a»: не больше 256 символов.');
    // Названа первая проблема по порядку; повторный параметр считается один раз.
    const twice = fill('{{a}} {{b}} {{a}}', {});
    assert.equal(twice.problem, 'Параметр «a»: введите значение.');
    assert.deepEqual(twice.invalid, ['a', 'b']);
  });

  it('итоговый текст — тоже не больше 8192 байт', () => {
    const big = 'x'.repeat(8180);
    assert.equal(fill(`${big} {{a}}`, { a: 'x'.repeat(11) }).text.length, 8192);
    assert.equal(fill(`${big} {{a}}`, { a: 'x'.repeat(12) }).problem, `Итоговый текст — не больше ${templateMaxBytes} байт в UTF-8.`);
    // Считаются байты: 16 значений по 256 кириллических букв — 4111 символов, но 8207 байт.
    const many = (count: number) => '{{д}} '.repeat(count).trim();
    const wide = () => ({ д: 'ж'.repeat(256) });
    assert.equal(utf8Length(fill(many(15), wide()).text), 7694);
    assert.equal(fill(many(15), wide()).problem, '');
    assert.equal(fill(many(16), wide()).problem, `Итоговый текст — не больше ${templateMaxBytes} байт в UTF-8.`);
    assert.equal(fill(many(16), wide()).text, '');
  });

  it('с испорченным шаблоном отказывает и показывает шаблон как есть', () => {
    const broken = fill('ls {{a', { a: 'x' });
    assert.equal(broken.problem, 'Шаблон содержит ошибку: Параметр не закрыт: после «{{» не хватает «}}».');
    assert.equal(broken.text, '');
    assert.deepEqual(broken.parts, [literal('ls {{a')]);
    assert.deepEqual(broken.invalid, []);
  });

  it('имена вроде constructor и __proto__ — обычные ключи, без значений из прототипа', () => {
    const names = ['constructor', '__proto__', 'toString'];
    const values = emptyValues(names);
    assert.equal(Object.getPrototypeOf(values), null);
    assert.deepEqual(Reflect.ownKeys(values).sort(), ['__proto__', 'constructor', 'toString']);
    names.forEach((name, i) => { values[name] = 'abc'[i]; });
    assert.equal(fill('{{constructor}} {{__proto__}} {{toString}}', values).text, 'a b c');
    assert.deepEqual(Reflect.ownKeys(emptyValues([])), []);
    // Чужой объект без своего ключа — значение отсутствует, а не берётся из прототипа.
    assert.equal(fill('{{toString}}', {}).problem, 'Параметр «toString»: введите значение.');
    assert.equal(fill('{{__proto__}}', JSON.parse('{}')).problem, 'Параметр «__proto__»: введите значение.');
    assert.equal(fill('{{constructor}}', { constructor: 'x' }).text, 'x');
    assert.equal(fill('{{a}}', deepFreeze({ a: 'x' })).text, 'x');
  });
});

describe('список', () => {
  const commands = [
    command(1, 'nginx', 'Docker', 'docker restart nginx'),
    command(2, 'Логи контейнера', ' Docker ', 'docker logs --tail {{n}} {{имя}}'),
    command(3, 'postgres', 'Docker', 'docker compose up -d'),
    command(4, 'Диск', '', 'df -h {{точка}}'),
    command(5, 'b-top', '', 'top -b -n 1'),
    command(6, 'A-disk', 'Tools', 'iostat -x'),
    command(7, 'nginx', '', 'service nginx status'),
  ];
  const shape = (items: readonly Command[], query = '') => groupCommands(items, query).map(g => [g.folder, g.items.map(c => c.id)]);

  it('группирует по папке: папки по алфавиту, «Без папки» в конце, внутри — по названию', () => {
    assert.deepEqual(shape(commands), [['Docker', [1, 3, 2]], ['Tools', [6]], ['', [5, 7, 4]]]);
    assert.deepEqual(shape([]), []);
    // Одинаковое название — по id; при равенстве без учёта регистра порядок не зависит от входа.
    assert.deepEqual(shape([command(9, 'same', 'X'), command(8, 'same', 'X')]), [['X', [8, 9]]]);
    assert.deepEqual(shape([command(2, 'same', 'X'), command(1, 'Same', 'X')]), [['X', [1, 2]]]);
    assert.deepEqual(shape([command(2, 'same', 'X'), command(1, 'Same', 'x')]), [['X', [2]], ['x', [1]]]);
    assert.deepEqual(shape([command(1, 'a', 'x'), command(2, 'b', 'X')]), [['X', [2]], ['x', [1]]]);
    assert.deepEqual(shape([command(1, 'a', 'X'), command(2, 'b', 'x')]), [['X', [1]], ['x', [2]]]);
    assert.deepEqual(folderOf({ id: 1, name: 'a', text: 'ls' } as Command), '');
  });

  it('поиск по названию, папке и шаблону без учёта регистра; без совпадений — пусто', () => {
    assert.deepEqual(shape(commands, 'NGINX'), [['Docker', [1]], ['', [7]]]);
    assert.deepEqual(shape(commands, ' docker '), [['Docker', [1, 3, 2]]]); // по папке — вся папка
    assert.deepEqual(shape(commands, '{{n}}'), [['Docker', [2]]]);
    assert.deepEqual(shape(commands, 'TOOLS'), [['Tools', [6]]]);
    assert.deepEqual(shape(commands, 'zzz'), []);
    assert.deepEqual(shape(commands, '   '), shape(commands));
    assert.equal(matches(command(1, 'a', '', 'df -h'), 'DF'), true);
    assert.equal(matches(command(1, 'a', '', 'df -h'), 'zz'), false);
  });

  it('имена папок — уникальные, без пустой, по алфавиту', () => {
    assert.deepEqual(folderNames(commands), ['Docker', 'Tools']);
    assert.deepEqual(folderNames([]), []);
  });

  it('только читает входной список', () => {
    for (const c of commands) deepFreeze(c);
    deepFreeze(commands);
    const before = commands.map(c => c.id);
    shape(commands);
    shape(commands, 'docker');
    folderNames(commands);
    assert.deepEqual(commands.map(c => c.id), before);
  });
});

describe('текст ошибки хранилища', () => {
  it('сообщение backend показывается как есть, недоступный runtime — общим текстом', () => {
    assert.equal(errorText(new Error('База закрыта другим процессом')), 'База закрыта другим процессом');
    assert.equal(errorText(new TypeError('Failed to fetch dynamically imported module')), 'Хранилище команд недоступно.');
    assert.equal(errorText('oops'), 'Хранилище команд недоступно.');
    assert.equal(errorText(undefined), 'Хранилище команд недоступно.');
  });
});

describe('collection', () => {
  it('вызывает main.Library.Collections с kind и запросом, ответ возвращает как есть', async () => {
    world.__collectionCalls = [];
    world.__collectionStub = { items: [command(42, 'Логи', 'Docker', 'docker logs')] };
    const saved = await collection<Command>('commands', { action: 'save', id: 0, name: 'Логи', folder: 'Docker', text: 'docker logs' });
    assert.equal(saved.savedId, 42);
    assert.deepEqual(saved.items.map(c => c.id), [42]);
    assert.deepEqual(world.__collectionCalls, [['main.Library.Collections', {
      kind: 'commands', action: 'save', id: 0, name: 'Логи', folder: 'Docker', text: 'docker logs'
    }]]);
  });

  it('list и delete у команд; те же действия у раскладок и закладок', async () => {
    world.__collectionCalls = [];
    world.__collectionStub = undefined;
    assert.deepEqual((await collection<Command>('commands', { action: 'list' })).items, []);
    assert.deepEqual((await collection<Command>('commands', { action: 'delete', id: 7 })).items, []);
    await collection<{ id: number }>('layouts', { action: 'save', name: 'work', layout: { tabs: [1] } });
    await collection<{ id: number }>('bookmarks', { action: 'save', profileId: 3, path: '/var/log' });
    assert.deepEqual(world.__collectionCalls.map(call => call[1]), [
      { kind: 'commands', action: 'list' },
      { kind: 'commands', action: 'delete', id: 7 },
      { kind: 'layouts', action: 'save', name: 'work', layout: { tabs: [1] } },
      { kind: 'bookmarks', action: 'save', profileId: 3, path: '/var/log' }
    ]);
    assert.ok(world.__collectionCalls.every(call => call[0] === 'main.Library.Collections'));
  });

  it('не кэширует: каждый вызов — новый RPC с текущим ответом', async () => {
    world.__collectionCalls = [];
    world.__collectionStub = { items: [command(1, 'a')] };
    const first = await collection<Command>('commands', { action: 'list' });
    world.__collectionStub = { items: [command(1, 'a'), command(2, 'b')] };
    const second = await collection<Command>('commands', { action: 'list' });
    assert.equal(world.__collectionCalls.length, 2);
    assert.deepEqual(first.items.map(c => c.id), [1]);
    assert.deepEqual(second.items.map(c => c.id), [1, 2]);
  });

  it('ошибка backend пробрасывается вызывающему', async () => {
    world.__collectionStub = { error: 'Команда не найдена' };
    await assert.rejects(collection<Command>('commands', { action: 'delete', id: 1 }), /Команда не найдена/);
  });
});
