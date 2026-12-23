// Общий RPC для трёх коллекций: команды, раскладки и закладки SFTP.
// Хелпер не хранит состояние и не кэширует ответы — состоянием владеет
// вызвавший компонент и сам решает, когда перечитать коллекцию.
const runtimePath = '/wails/runtime.js';

export type CollectionKind = 'commands' | 'layouts' | 'bookmarks';

// Поля, не относящиеся к действию, backend игнорирует.
export type CollectionRequest = {
  action: 'list' | 'save' | 'delete';
  id?: number;
  name?: string;
  folder?: string;
  text?: string;
  profileId?: number;
  path?: string;
  layout?: unknown;
};

export type CollectionResponse<T> = { items: T[]; savedId?: number };

// list — вся коллекция; save — с id существующего элемента или 0 для нового,
// в ответе savedId; delete — по id.
export async function collection<T>(kind: CollectionKind, request: CollectionRequest): Promise<CollectionResponse<T>> {
  const { Call } = await import(/* @vite-ignore */ runtimePath);
  return Call.ByName('main.Library.Collections', { kind, ...request });
}
