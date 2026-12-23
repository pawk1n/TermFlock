// Адрес профиля в виде user@host:port — общая строка для списка серверов,
// формы и PaneState.address. Вынесен из library.ts, чтобы чистая логика
// меток (environment.ts) работала под Node без импорта svelte/store.
import type { Profile } from './library';

export function endpoint(p: Profile): string {
  const host = p.host.includes(':') && !p.host.startsWith('[') ? `[${p.host}]` : p.host;
  return `${p.user}@${host}:${p.port}`;
}
