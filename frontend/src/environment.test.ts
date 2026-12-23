// Автотесты чистой логики цветовых меток окружений: правила имён и цветов,
// наследование, режимы редактора и метки открытых панелей.
import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  cleanEnvironment, contrast, customColor, editableEnvironment, environmentLabel, environmentMode, environmentNameMax,
  environmentNameProblem, environmentColorProblem, environmentProblem, environmentPresets, folderEnvironment,
  isEnvironmentColor, labelColors, paneLabels, profileEnvironment, switchEnvironment, type EnvironmentLabel
} from './environment.ts';
import { endpoint } from './endpoint.ts';
import type { Folder, Profile } from './library';
import type { Pane } from './workspace.ts';
import { blank, profile } from './workspaceFixtures.ts';

// Поля метки (как в снимке) и ожидаемый результат разрешения — разные имена.
const PROD = { environment: 'PROD', environmentColor: '#ef4444' };
const DEV = { environment: 'DEV', environmentColor: '#22c55e' };
const prodLabel: EnvironmentLabel = { name: 'PROD', color: '#ef4444' };
const devLabel: EnvironmentLabel = { name: 'DEV', color: '#22c55e' };
const folder = (id: number, fields: Partial<Folder> = {}): Folder => ({ id, name: `Папка ${id}`, ...fields });
const pane = (id: number, profileId: number, address = ''): Pane => ({ id, ...blank, profileId, address });
const library = (profiles: Profile[], folders: Folder[] = [folder(1, PROD)]) => ({ profiles, folders });

describe('endpoint', () => {
  it('тот же вид адреса, что PaneState.address панели: IPv6 в скобках, обычный хост как есть', () => {
    assert.equal(endpoint(profile(1)), 'root@host1:22');
    assert.equal(endpoint({ ...profile(1), host: '::1', port: 2222 }), 'root@[::1]:2222');
    assert.equal(endpoint({ ...profile(1), host: '[fe80::1]' }), 'root@[fe80::1]:22');
  });
});

describe('правила полей метки', () => {
  it('имя: 1–16 кодовых точек после trim, без управляющих, format-символов и разделителей строк', () => {
    assert.equal(environmentNameMax, 16);
    assert.equal(environmentNameProblem('PROD'), '');
    assert.equal(environmentNameProblem('  Облако  '), '');
    assert.equal(environmentNameProblem('a'.repeat(16)), '');
    assert.equal(environmentNameProblem('Мой стенд'), ''); // внутренние пробелы допустимы
    // Эмодзи — одна кодовая точка и две UTF-16 единицы: считаем кодовые точки.
    assert.equal(environmentNameProblem('👍'.repeat(16)), '');
    assert.equal(environmentNameProblem('   '), 'Введите имя метки окружения.');
    assert.equal(environmentNameProblem(''), 'Введите имя метки окружения.');
    assert.match(environmentNameProblem('a'.repeat(17)), /16/);
    assert.match(environmentNameProblem('👍'.repeat(17)), /16/);
    for (const bad of ['a\tb', 'a\nb', '\u0001', 'a\u007fb', 'a\u0085b', 'PROD\u202E', '\u200EPROD', '\u061C', 'a\u200Db',
      'a\u200Bb', 'a\uFEFFb', 'a\u2028b', 'a\u2029b', 'a\u2066b']) {
      assert.match(environmentNameProblem(bad), /управляющих/, JSON.stringify(bad));
    }
    // Края trim обрабатывает сам: JS trim убирает BOM, а NEL (Cc) остаётся и отвергается.
    assert.equal(environmentNameProblem('a\uFEFF'), '');
    assert.match(environmentNameProblem('\u0085a'), /управляющих/);
  });

  it('цвет: строго # и шесть hex-цифр, регистр не важен', () => {
    assert.equal(environmentColorProblem('#2f6fd0'), '');
    assert.equal(environmentColorProblem('#2F6FD0'), '');
    for (const bad of ['#fff', '2f6fd0', '#2f6fd0f', '#2f6fd', '#2f6fd ', '#gggggg', '', '#', '#2f6fd00']) {
      assert.equal(isEnvironmentColor(bad), false, bad);
      assert.match(environmentColorProblem(bad), /#RRGGBB/, bad);
    }
    assert.equal(isEnvironmentColor(undefined), false);
    assert.equal(isEnvironmentColor(42), false);
  });

  it('normalize: trim, нижний регистр hex, явный boolean; отсутствующие поля — пустые', () => {
    assert.deepEqual(cleanEnvironment({}), { environment: '', environmentColor: '', environmentDisabled: false });
    assert.deepEqual(cleanEnvironment({ environment: ' PROD ', environmentColor: '#EF4444', environmentDisabled: true }),
      { environment: 'PROD', environmentColor: '#ef4444', environmentDisabled: true });
  });

  it('общая проверка: пустая пара допустима, имя и цвет — только вместе, без метки — без имени и цвета', () => {
    assert.equal(environmentProblem({}), '');
    assert.equal(environmentProblem({ environment: '', environmentColor: '', environmentDisabled: false }), '');
    assert.equal(environmentProblem({ environmentDisabled: true }), '');
    assert.equal(environmentProblem(PROD), '');
    assert.match(environmentProblem({ environment: 'PROD' }), /#RRGGBB/);
    assert.match(environmentProblem({ environmentColor: '#ef4444' }), /имя/);
    assert.match(environmentProblem({ environment: 'a'.repeat(17), environmentColor: '#ef4444' }), /16/);
    assert.match(environmentProblem({ ...PROD, environmentDisabled: true }), /без метки/);
  });

  it('собственная метка — только корректная пара; цвет приводится к нижнему регистру', () => {
    assert.deepEqual(environmentLabel({ environment: 'DEV', environmentColor: '#22C55E' }), devLabel);
    assert.equal(environmentLabel({ environment: 'DEV', environmentColor: '' }), undefined);
    assert.equal(environmentLabel({ environment: '', environmentColor: '#22c55e' }), undefined);
    assert.equal(environmentLabel({ environment: 'DEV', environmentColor: 'red' }), undefined);
    assert.equal(environmentLabel({}), undefined);
  });
});

describe('наследование', () => {
  it('своя метка важнее папки; без своей — метка текущей папки по folderId', () => {
    assert.deepEqual(profileEnvironment({ ...profile(1), folderId: 1 }, [folder(1, PROD)]), prodLabel);
    assert.deepEqual(profileEnvironment({ ...profile(1), folderId: 1, ...DEV }, [folder(1, PROD)]), devLabel);
    assert.deepEqual(profileEnvironment({ ...profile(1), folderId: 1, ...PROD }, [folder(1, DEV)]), prodLabel);
    // Имя без цвета — не метка: своей метки нет, наследование остаётся.
    assert.deepEqual(profileEnvironment({ ...profile(1), folderId: 1, environment: 'DEV' }, [folder(1, PROD)]), prodLabel);
  });

  it('явный отказ отменяет наследование, даже если остались имя или цвет', () => {
    const p = { ...profile(1), folderId: 1, environmentDisabled: true };
    assert.equal(profileEnvironment(p, [folder(1, PROD)]), undefined);
    assert.equal(profileEnvironment({ ...p, ...PROD }, [folder(1, PROD)]), undefined);
  });

  it('без папки, с удалённой папкой или без метки у папки метки нет', () => {
    assert.equal(profileEnvironment(profile(1), [folder(1, PROD)]), undefined);
    assert.equal(profileEnvironment({ ...profile(1), folderId: 7 }, [folder(1, PROD)]), undefined);
    assert.equal(profileEnvironment({ ...profile(1), folderId: 1 }, [folder(1)]), undefined);
    assert.equal(profileEnvironment({ ...profile(1), folderId: 1 }, []), undefined);
    assert.deepEqual(folderEnvironment(folder(1, PROD)), prodLabel);
    assert.equal(folderEnvironment(folder(1)), undefined);
    assert.equal(folderEnvironment(undefined), undefined);
  });
});

describe('редактор', () => {
  it('режим по сохранённым полям: профиль без полей — «Из папки», папка — «Без метки»', () => {
    assert.equal(environmentMode({}), 'inherit');
    assert.equal(environmentMode({ environment: '', environmentColor: '', environmentDisabled: false }), 'inherit');
    assert.equal(environmentMode({}, true), 'none');
    assert.equal(environmentMode({ environmentDisabled: true }), 'none');
    for (const preset of environmentPresets) {
      assert.equal(environmentMode({ environment: preset.name, environmentColor: preset.color.toUpperCase() }), preset.name);
    }
    assert.equal(environmentMode(PROD), 'custom');
    assert.equal(environmentMode(DEV), 'custom');
    assert.equal(environmentMode({ environment: 'prod', environmentColor: '#ef4444' }), 'custom');
    assert.equal(environmentMode({ environment: 'prod', environmentColor: '#ef4444' }, true), 'custom');
    // Неполная пара открывается как «Своя метка», чтобы дополнить, а не потерять.
    assert.equal(environmentMode({ environment: 'DEV', environmentColor: '' }), 'custom');
    assert.equal(environmentMode({ environmentColor: '#22c55e' }), 'custom');
  });

  it('выбор режима задаёт канонические поля; своя метка берётся из черновика', () => {
    assert.deepEqual(switchEnvironment('inherit', devLabel), { environment: '', environmentColor: '', environmentDisabled: false });
    assert.deepEqual(switchEnvironment('none', devLabel), { environment: '', environmentColor: '', environmentDisabled: true });
    for (const preset of environmentPresets) {
      assert.deepEqual(switchEnvironment(preset.name, devLabel), { environment: preset.name, environmentColor: preset.color,
        environmentDisabled: false });
    }
    assert.deepEqual(switchEnvironment('custom', devLabel), { ...DEV, environmentDisabled: false });
  });

  it('при открытии поля соответствуют показанному режиму: отказ очищает остатки, остальное сохраняется', () => {
    assert.deepEqual(editableEnvironment({ ...PROD, environmentDisabled: true }),
      { environment: '', environmentColor: '', environmentDisabled: true });
    assert.deepEqual(editableEnvironment({ environment: 'DEV', environmentColor: '' }),
      { environment: 'DEV', environmentColor: '', environmentDisabled: false });
    assert.deepEqual(editableEnvironment({ environment: ' PROD ', environmentColor: '#EF4444' }),
      { environment: 'PROD', environmentColor: '#ef4444', environmentDisabled: false });
    assert.deepEqual(editableEnvironment({}), { environment: '', environmentColor: '', environmentDisabled: false });
  });
});

describe('метки панелей', () => {
  const web = { ...profile(1), folderId: 1 };
  const address = endpoint(web);

  it('панель получает метку своего профиля, включая наследованную от папки', () => {
    const labels = paneLabels([pane(10, 0, address), pane(11, 1, address), pane(12, 2, '')], library([web, profile(2)]));
    assert.equal(labels.get(10), undefined); // разовое подключение без профиля
    assert.deepEqual(labels.get(11), prodLabel);
    assert.equal(labels.get(12), undefined); // адреса ещё нет
  });

  it('перепривязанный к другому адресу профиль не даёт открытой панели метку чужого сервера', () => {
    const moved = { ...web, host: 'other' };
    const labels = paneLabels([pane(11, 1, address)], library([moved]));
    assert.equal(labels.get(11), undefined);
    // А панель, подключённая к новому адресу, метку получает.
    assert.deepEqual(paneLabels([pane(11, 1, endpoint(moved))], library([moved])).get(11), prodLabel);
  });

  it('метка берётся из текущей библиотеки: правка профиля или папки меняет её без переподключения', () => {
    assert.deepEqual(paneLabels([pane(11, 1, address)], library([{ ...web, ...DEV }, profile(2)])).get(11), devLabel);
    assert.deepEqual(paneLabels([pane(11, 1, address)], library([web], [folder(1, { environment: 'STAGE',
      environmentColor: '#e5873a' })])).get(11), { name: 'STAGE', color: '#e5873a' });
    assert.equal(paneLabels([pane(11, 1, address)], library([{ ...web, environmentDisabled: true }])).get(11), undefined);
    assert.equal(paneLabels([pane(11, 1, address)], library([])).get(11), undefined); // профиль удалён
  });
});

describe('цвета бейджа', () => {
  it('пресеты — пять уникальных имён с корректными, различными цветами и контрастом текста не ниже 4.5', () => {
    assert.deepEqual(environmentPresets.map(p => p.name), ['PROD', 'STAGE', 'DEV', 'TEST', 'LAB']);
    const colors = [...environmentPresets.map(p => p.color), customColor];
    assert.equal(new Set(colors).size, colors.length);
    for (const color of colors) {
      assert.ok(isEnvironmentColor(color), color);
      const badge = labelColors(color);
      assert.equal(badge.background, color);
      assert.ok(contrast(badge.background, badge.foreground) >= 4.5, `${color} → ${badge.foreground}`);
    }
  });

  it('текст тёмный на светлом фоне и белый на тёмном, что читаемее', () => {
    assert.deepEqual(labelColors('#ffffff'), { background: '#ffffff', foreground: '#000000' });
    assert.deepEqual(labelColors('#000000'), { background: '#000000', foreground: '#ffffff' });
    assert.equal(labelColors('#EF4444').foreground, '#000000');
    assert.ok(contrast('#777777', labelColors('#777777').foreground) >= 4.5);
    assert.equal(labelColors('#c93c3c').foreground, '#ffffff');
    assert.ok(contrast('#ffffff', '#000000') > 20);
  });
});
