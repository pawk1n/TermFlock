// Цветовые метки окружений (PROD, STAGE, DEV, TEST, LAB или своя): чистая
// логика без UI. Backend хранит сырые поля профиля и папки; пресеты, правила
// и наследование определяет клиент. Модуль зависит только от endpoint.ts и
// типов, поэтому работает под Node в модульных тестах.
import { endpoint } from './endpoint.ts';
import type { Folder, Profile } from './library';
import type { Pane } from './workspace.ts';

// Сырые поля метки; в снимке библиотеки и у разовых подключений их может не быть.
export type LabelFields = { environment?: string; environmentColor?: string; environmentDisabled?: boolean };
export type EnvironmentLabel = { name: string; color: string };

export const environmentNameMax = 16;
// Цвет новой своей метки: жёлтый вне палитры пресетов, тёмный текст читаем.
export const customColor = '#d4a72c';

export const environmentPresets = [
  { name: 'PROD', color: '#c93c3c' },
  { name: 'STAGE', color: '#e5873a' },
  { name: 'DEV', color: '#3fae62' },
  { name: 'TEST', color: '#2f6fd0' },
  { name: 'LAB', color: '#8552cc' },
] as const;

export type EnvironmentMode = 'inherit' | 'none' | 'custom' | (typeof environmentPresets)[number]['name'];

// Те же классы, что отвергает backend: управляющие (Cc), format-символы (Cf —
// bidi-управление, ZWSP, ZWJ, BOM) и разделители строк и абзацев (Zl, Zp).
const forbiddenLabelChar = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u;

export function cleanEnvironmentName(name: string | undefined): string {
  return typeof name === 'string' ? name.trim() : '';
}

export function cleanEnvironmentColor(color: string | undefined): string {
  return typeof color === 'string' ? color.trim().toLowerCase() : '';
}

// Строго # и шесть hex-цифр; регистр не важен.
export function isEnvironmentColor(color: unknown): color is string {
  return typeof color === 'string' && /^#[\da-f]{6}$/i.test(color);
}

export function environmentNameProblem(name: string): string {
  const value = cleanEnvironmentName(name);
  if (!value) return 'Введите имя метки окружения.';
  if ([...value].length > environmentNameMax) {
    return `Имя метки окружения — не больше ${environmentNameMax} символов.`;
  }
  if (forbiddenLabelChar.test(value)) return 'Имя метки окружения не должно содержать управляющих и невидимых символов.';
  return '';
}

export function environmentColorProblem(color: string): string {
  return isEnvironmentColor(color) ? '' : 'Цвет метки окружения — код вида #RRGGBB, например #2f6fd0.';
}

// Поля к сохранению: trim, нижний регистр hex, явный boolean.
export function cleanEnvironment(fields: LabelFields): Required<LabelFields> {
  return { environment: cleanEnvironmentName(fields.environment),
    environmentColor: cleanEnvironmentColor(fields.environmentColor), environmentDisabled: !!fields.environmentDisabled };
}

// Ошибка в сохраняемых полях или '' — пустая пара допустима (наследование
// или отсутствие метки), имя и цвет задаются только вместе.
export function environmentProblem(fields: LabelFields): string {
  const name = cleanEnvironmentName(fields.environment), color = cleanEnvironmentColor(fields.environmentColor);
  if (fields.environmentDisabled) {
    return name || color ? 'У сервера без метки окружения не может быть имени или цвета.' : '';
  }
  if (!name && !color) return '';
  return environmentNameProblem(name) || environmentColorProblem(color);
}

// Собственная метка из полей: непустое имя и корректный цвет, иначе нет.
export function environmentLabel(fields: LabelFields): EnvironmentLabel | undefined {
  const name = cleanEnvironmentName(fields.environment);
  return name && isEnvironmentColor(fields.environmentColor)
    ? { name, color: cleanEnvironmentColor(fields.environmentColor) } : undefined;
}

export function folderEnvironment(folder: Folder | undefined): EnvironmentLabel | undefined {
  return folder && environmentLabel(folder);
}

// Явный отказ отменяет наследование; иначе своя метка, иначе метка текущей
// папки профиля. Некорректная пара (имя без цвета) меткой не считается.
export function profileEnvironment(profile: Profile, folders: readonly Folder[]): EnvironmentLabel | undefined {
  if (profile.environmentDisabled) return undefined;
  return environmentLabel(profile) ?? folderEnvironment(folders.find(f => f.id === profile.folderId));
}

// Режим редактора для сохранённых полей. У профиля пустые поля — «Из папки»,
// у папки — «Без метки». Отличающийся цвет при том же имени — своя метка.
export function environmentMode(fields: LabelFields, isFolder = false): EnvironmentMode {
  if (!isFolder && fields.environmentDisabled) return 'none';
  const name = cleanEnvironmentName(fields.environment);
  const color = cleanEnvironmentColor(fields.environmentColor);
  if (!name && !color) return isFolder ? 'none' : 'inherit';
  return environmentPresets.find(p => p.name === name && p.color === color)?.name ?? 'custom';
}

// Поля после выбора режима. Своя метка берётся из черновика, который
// редактор сохраняет при переключении режимов.
export function switchEnvironment(mode: EnvironmentMode, draft: EnvironmentLabel): Required<LabelFields> {
  if (mode === 'inherit') return { environment: '', environmentColor: '', environmentDisabled: false };
  if (mode === 'none') return { environment: '', environmentColor: '', environmentDisabled: true };
  const preset = environmentPresets.find(p => p.name === mode);
  if (preset) return { environment: preset.name, environmentColor: preset.color, environmentDisabled: false };
  return { environment: draft.name, environmentColor: draft.color, environmentDisabled: false };
}

// Поля при открытии редактора: соответствуют показанному режиму. Явный отказ
// очищает случайно оставшиеся имя и цвет (backend такую пару не принимает).
export function editableEnvironment(fields: LabelFields): Required<LabelFields> {
  return environmentMode(fields) === 'none' ? switchEnvironment('none', { name: '', color: '' })
    : cleanEnvironment(fields);
}

export type LibraryLike = { profiles: readonly Profile[]; folders: readonly Folder[] };

// Метки открытых панелей по ID панели. Совпадения ID профиля недостаточно:
// профиль могли перепривязать к другому адресу во время сеанса, и тогда его
// метка описывает другой сервер — панель остаётся без метки.
export function paneLabels(panes: readonly Pane[], library: LibraryLike): ReadonlyMap<number, EnvironmentLabel | undefined> {
  const profiles = new Map(library.profiles.map(p => [p.id, p]));
  const labels = new Map<number, EnvironmentLabel | undefined>();
  for (const pane of panes) {
    const profile = pane.address && pane.profileId ? profiles.get(pane.profileId) : undefined;
    labels.set(pane.id, profile && endpoint(profile) === pane.address
      ? profileEnvironment(profile, library.folders) : undefined);
  }
  return labels;
}

const darkText = '#000000', lightText = '#ffffff';

function luminance(color: string): number {
  const channel = (at: number) => {
    const c = parseInt(color.slice(at, at + 2), 16) / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * channel(1) + 0.7152 * channel(3) + 0.0722 * channel(5);
}

// Контраст WCAG для корректных цветов #RRGGBB.
export function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

// Цвета бейджа: фон — цвет метки, текст — тёмный или белый, что читаемее.
export function labelColors(color: string): { background: string; foreground: string } {
  const background = cleanEnvironmentColor(color);
  return { background, foreground: contrast(background, darkText) >= contrast(background, lightText) ? darkText : lightText };
}
