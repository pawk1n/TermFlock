import { writable } from 'svelte/store';
import { control, openStream } from './stream';

export type Scope = '' | 'device' | 'session';
export type Draft = { value: string; scope: Scope; forget?: boolean };
export function freshDraft(): Draft { return { value: '', scope: '' }; }

export type Folder = { id: number; name: string };
export type Profile = {
  id: number; name: string; folderId: number; favorite: boolean; lastUsed: number;
  host: string; user: string; port: number;
  auth: 'password' | 'key' | 'agent' | 'interactive'; keyPath: string; mfa: boolean;
  saved?: Scope;
};
type Snapshot = { profiles: Profile[]; folders: Folder[]; savedId?: number; warning?: string };
type Request =
  | { action: 'list' }
  | { action: 'saveFolder'; folder: Folder }
  | { action: 'saveProfile'; profile: Profile; draft?: Draft }
  | { action: 'moveProfile'; id: number; folderId: number }
  | { action: 'deleteFolder' | 'deleteProfile' | 'toggleFavorite' | 'touch'; id: number };

export const library = writable<Snapshot>({ profiles: [], folders: [] });
export const libraryError = writable('');
const runtimePath = '/wails/runtime.js';
let queue = Promise.resolve();

async function saveSecret(profile: Profile, draft: Draft): Promise<Snapshot> {
  const stream = await openStream('saveProfile');
  try {
    return await new Promise<Snapshot>((resolve, reject) => {
      stream.onopen = () => control(stream, { profile, change: draft.forget
        ? { scope: 'forget' } : { scope: draft.scope, value: draft.value } });
      stream.onmessage = ({ data }) => {
        try {
          const response = JSON.parse(new TextDecoder().decode(data));
          if (response.error) reject(new Error(response.error));
          else resolve(response);
        } catch (e) { reject(e); }
      };
      stream.onclose = stream.onerror = () => reject(new Error('Не удалось сохранить профиль.'));
    });
  } finally {
    stream.close();
  }
}

// A successful login can update recents while the user is editing a different
// profile. Never let an older response replace a newer snapshot.
export function apply(request: Request) {
  const result = queue.then(async () => {
    const { Call } = await import(/* @vite-ignore */ runtimePath);
    const data: Snapshot = request.action === 'saveProfile'
      ? await saveSecret(request.profile, request.draft ?? freshDraft())
      : await Call.ByName('main.Library.Apply', request);
    library.set(data);
    libraryError.set(data.warning ?? '');
    return data.profiles.find(p => p.id === data.savedId);
  });
  queue = result.then(() => {}, () => {});
  return result;
}

export function errorText(e: unknown) {
  return e instanceof Error && e.name !== 'TypeError' ? e.message : 'База подключений недоступна.';
}

export function refresh(request: Request = { action: 'list' }) {
  return apply(request).catch(e => libraryError.set(errorText(e)));
}

export function blank(): Profile {
  return { id: 0, name: '', folderId: 0, favorite: false, lastUsed: 0,
    host: '', user: '', port: 22, auth: 'password', keyPath: '', mfa: false };
}

export function normalize(p: Profile): Profile {
  return { ...p, name: p.name.trim(), user: p.user.trim(),
    host: p.host.trim().replace(/^\[([a-fA-F0-9:]+)\]$/, '$1'),
    keyPath: p.auth === 'key' ? p.keyPath.trim() : '', mfa: p.auth !== 'interactive' && p.mfa };
}

export function endpoint(p: Profile) {
  const host = p.host.includes(':') && !p.host.startsWith('[') ? `[${p.host}]` : p.host;
  return `${p.user}@${host}:${p.port}`;
}

export function loginTarget(p: Profile) {
  return JSON.stringify([endpoint(p), p.auth, p.auth === 'key' ? p.keyPath : '']);
}

export function matches(p: Profile, query: string) {
  return `${p.name} ${endpoint(p)}`.toLowerCase().includes(query.trim().toLowerCase());
}

export function quickProfile(text: string): Profile | null {
  const parts = /^(?:([^@\s:/\\]+)@)?(\[[\da-fA-F:]+\]|[\w.-]+)(?::(\d{1,5}))?$/.exec(text.trim());
  if (!parts) return null;
  const port = Number(parts[3] ?? 22);
  if (!port || port > 65535) return null;
  return normalize({ ...blank(), user: parts[1] ?? '', host: parts[2], port });
}
