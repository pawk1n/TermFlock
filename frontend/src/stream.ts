// Wails injects the runtime into the embedded asset server, not the Vite bundle.
const runtimePath = '/wails/runtime.js';
const encoder = new TextEncoder();
const decoder = new TextDecoder();

export type Prompt =
  | { type: 'password' | 'passphrase' }
  | { type: 'trust'; algorithm: string; fingerprint: string }
  | { type: 'challenge'; name: string; instruction: string; questions: string[] | null; echo: boolean[] | null };

export type RemoteEntry = {
  name: string; kind: 'dir' | 'file' | 'link' | 'other';
  size: number; mtime: number; mode: string; owner: string;
};
export type FileEvent =
  | { type: 'sftp'; id: number; error?: string; cancelled?: boolean;
      listing?: { path: string; entries: RemoteEntry[]; skipped?: number } }
  | { type: 'sftpProgress'; id: number; name: string; done: number; total: number };

export type Event = Prompt | FileEvent
  | { type: 'ready'; profileId: number; warning: string }
  | { type: 'ended'; code?: number }
  | { type: 'error'; message: string };

export async function pickKey(): Promise<string> {
  const { Dialogs } = await import(/* @vite-ignore */ runtimePath);
  return Dialogs.OpenFile({ Title: 'Выберите закрытый SSH-ключ', CanChooseFiles: true, ShowHiddenFiles: true });
}

export async function openStream(name = 'terminal'): Promise<WebSocket> {
  const { Stream } = await import(/* @vite-ignore */ runtimePath);
  return Stream(name);
}

export function control(stream: WebSocket, message: object) {
  if (stream.readyState === stream.OPEN) stream.send(encoder.encode(JSON.stringify(message)));
}

export function input(stream: WebSocket, bytes: Uint8Array) {
  if (stream.readyState !== stream.OPEN) return;
  const frame = new Uint8Array(bytes.length + 1);
  frame.set(bytes, 1);
  stream.send(frame);
}

export function decode(data: ArrayBuffer): Event | Uint8Array {
  const frame = new Uint8Array(data);
  return frame[0] === 0 ? frame.subarray(1) : JSON.parse(decoder.decode(frame));
}
