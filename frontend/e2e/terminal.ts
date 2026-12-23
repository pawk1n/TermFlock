import { expect, type Page, type WebSocketRoute } from '@playwright/test';
import type { Folder, Profile } from '../src/library';
import type { RemoteEntry } from '../src/stream';

export type Stream = {
  socket: WebSocketRoute;
  input: string;
  closed: boolean;
  acks: number;
  cols: number;
  files: { action: string; id: number; dir?: string; name?: string; newName?: string }[];
};

// Реальные Svelte и xterm.js, но без базы профилей и внешних подключений.
// Подменяем только runtime Wails и вторую сторону его двоичного потока.
type Options = {
  withProfile?: boolean;
  pendingHost?: string;
  library?: { profiles: Profile[]; folders: Folder[] };
  collectionRequest?: (request: Record<string, unknown>) => unknown;
  listing?: (dir: string) => {path: string; entries: RemoteEntry[]};
};

function replace<T extends { id: number }>(items: T[], item: T) {
  const index = items.findIndex(x => x.id === item.id);
  if (index < 0) throw new Error(`Нет тестовой записи с id=${item.id}`);
  items[index] = item;
}

export async function startApp(page: Page, options: Options = {}) {
  const { profiles, folders }: NonNullable<Options['library']> = options.library ?? { folders: [], profiles: options.withProfile
    ? [{ id: 1, name: 'Стенд', host: 'profile.test', user: 'tester', port: 22,
      auth: 'agent', folderId: 0, lastUsed: 0, favorite: false, keyPath: '', mfa: false }] : [] };
  const streams: Stream[] = [];
  await page.exposeFunction('testCollections', (request: Record<string, unknown>) => {
    if (!options.collectionRequest) throw new Error('Неожиданный запрос коллекции');
    return options.collectionRequest(request);
  });
  // Два пути сохранения в Wails: папки через RPC, профили через отдельный поток.
  await page.exposeFunction('testLibrary', (request: { action: string; folder?: Folder }) => {
    if (request.action === 'saveFolder' && request.folder) replace(folders, request.folder);
    return { profiles, folders };
  });
  await page.routeWebSocket('**/test-saveProfile', socket => {
    socket.onMessage(data => {
      const { profile }: { profile: Profile } = JSON.parse(Buffer.from(data).toString());
      replace(profiles, profile);
      socket.send(Buffer.from(JSON.stringify({ profiles, folders, savedId: profile.id })));
    });
  });
  await page.route('**/wails/runtime.js', route => route.fulfill({
    contentType: 'text/javascript',
    body: `
      export const Call = { ByName: (name, request) => name === 'main.Library.Collections'
        ? window.testCollections(request) : window.testLibrary(request) };
      export function Stream(name) {
        if (!['terminal', 'saveProfile'].includes(name)) throw new Error('Unexpected stream: ' + name);
        const socket = new WebSocket('ws://' + location.host + '/test-' + name);
        socket.binaryType = 'arraybuffer';
        return socket;
      }`
  }));
  await page.routeWebSocket('**/test-terminal', socket => {
    const stream: Stream = { socket, input: '', closed: false, acks: 0, cols: 0, files: [] };
    streams.push(stream);
    socket.onClose(() => { stream.closed = true; });
    socket.onMessage(data => {
      const bytes = Buffer.from(data);
      if (bytes[0] === 0) {
        stream.input += bytes.subarray(1).toString();
        return;
      }
      const message = JSON.parse(bytes.toString());
      if (message.mode === 'ssh') {
        stream.cols = message.cols;
        if (message.host !== options.pendingHost) {
          socket.send(Buffer.from(JSON.stringify({ type: 'ready', profileId: message.profileId, warning: '' })));
        }
      } else if (message.type === 'ack') stream.acks += message.count;
      else if (message.type === 'resize') stream.cols = message.cols;
      else if (message.type === 'sftp') {
        const { id, action } = message.request;
        stream.files.push(options.listing ? message.request : { id, action });
        if (action === 'list') socket.send(Buffer.from(JSON.stringify({
          type: 'sftp', id, listing: options.listing?.(message.request.dir) ?? { path: '/home', entries: [] }
        })));
      }
    });
  });
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'Подключение по SSH' })).toBeVisible();
  return streams;
}

export async function connect(page: Page, host: string) {
  await page.getByRole('button', { name: 'Быстрое подключение' }).click();
  const address = page.getByRole('textbox', { name: 'Адрес или название' });
  await address.fill(`tester@${host}`);
  await address.press('Enter');
  const pane = page.getByRole('region', { name: `tester@${host}:22`, exact: true });
  await expect(pane.getByText('SSH подключён')).toBeVisible();
  await expect(pane.getByRole('textbox', { name: 'Terminal input' })).toBeFocused();
  return pane;
}
