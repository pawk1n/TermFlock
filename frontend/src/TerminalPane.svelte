<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { Terminal } from '@xterm/xterm';
  import { FitAddon } from '@xterm/addon-fit';
  import '@xterm/xterm/css/xterm.css';
  import { ArrowRight, BookmarkPlus, ChevronDown, CircleStop, FolderOpen, LogOut, Maximize2, Minimize2,
    ShieldCheck, Terminal as TerminalIcon, Unplug, X } from '@lucide/svelte';
  import { control, decode, input, openStream, type Prompt } from './stream';
  import { blank, endpoint, freshDraft, library, loginTarget, normalize, refresh, type Draft, type Profile } from './library';
  import { elapsed, history } from './history';
  import ConnectionFields from './ConnectionFields.svelte';
  import type { PaneState } from './workspace';
  import AuthPrompt from './AuthPrompt.svelte';
  import SftpPanel from './SftpPanel.svelte';
  import EnvironmentBadge from './EnvironmentBadge.svelte';
  import type { EnvironmentLabel } from './environment';
  import { theme, terminalThemes } from './theme';
  import { inspectPaste } from './safePaste';
  import PasteDialog from './PasteDialog.svelte';

  export let visible: boolean;
  export let focused: boolean;
  export let grouped: boolean;
  export let maximized: boolean;
  // Метка окружения из текущей библиотеки (App): меняет только бейдж и полосу
  // заголовка, не состояние панели и не подключение.
  export let label: EnvironmentLabel | undefined;
  export let onMaximize: () => void;
  export let onMenu: (e: MouseEvent) => void;
  export let draggable: boolean;
  export let onDrag: (e: DragEvent) => void;
  export let onDragEnd: () => void;
  export let initial: Profile | undefined;
  export let manual = false;
  export let save: (profile: Profile, onSave: (p: Profile) => void, draft?: Draft) => void;
  export let onClose: () => void;
  export let onInterrupt: () => void;
  export let update: (state: PaneState) => void;

  let mountEl: HTMLDivElement;
  let term: Terminal | undefined;
  let fit: FitAddon | undefined;
  let formEl: HTMLFormElement;
  // A pane owns its connection parameters even if the saved profile is edited.
  let profile = initial ? { ...initial } : blank();
  let draft = freshDraft();
  let override = false;
  let started = 0, duration = '', lastAddress = '', outcome = '', warning = '';
  let lost = false;
  let savedTarget = initial?.id ? loginTarget(initial) : '';
  let finished = false;
  let status: 'idle' | 'connecting' | 'active' = 'idle';
  let message = '';
  let size = '';
  let question: Prompt | null = null;
  let stream: WebSocket | undefined;
  let files: SftpPanel | undefined;
  let filesVisible = false, filesOpened = false, transferring = false;
  let attempt = 0;
  let pendingPaste: { text: string; id: number; terminal: Terminal; socket: WebSocket } | undefined;
  const encoder = new TextEncoder();
  $: address = endpoint(profile);
  $: linked = savedTarget === loginTarget(profile) ? profile.id : 0;
  $: bookmarkProfile = linked && $library.profiles.some(p => p.id === linked && endpoint(p) === address) ? linked : 0;
  $: if (term) term.options.theme = terminalThemes[$theme];
  $: if (!visible || !focused || status !== 'active' || question) pendingPaste = undefined;
  $: title = linked ? profile.name : editing ? profile.host.trim() || 'Новая сессия' : address;
  $: editing = status === 'idle' && !finished;
  $: empty = editing && !initial && !profile.host && !profile.user && !profile.keyPath &&
    profile.port === 22 && profile.auth === 'password' && !profile.mfa && !message && !draft.value && !draft.scope;
  $: update({ title, status, pending: !!question, error: !!message && !lost, lost, transferring, empty, profileId: linked, address });
  let wasSelected = false;
  $: syncFocus(visible && focused, editing, status, question);

  function syncFocus(selected: boolean, form: boolean, state: string, prompt: Prompt | null) {
    if (selected) void focusPane(form, state, prompt, !wasSelected);
    wasSelected = selected;
  }

  // Re-selecting the current pane doesn't change its props, but the tab
  // button may have taken keyboard focus from the terminal.
  export function focus() {
    return focusPane(editing, status, question, true);
  }

  async function focusPane(form: boolean, state: string, prompt: Prompt | null, selected: boolean) {
    await tick();
    if (!visible || !focused || !mountEl?.isConnected || document.querySelector('dialog[open], [role="menu"]')) return;
    const target = document.activeElement;
    // Изменение состояния SSH не должно уводить курсор из поиска или с разделителя.
    if (!selected && target?.matches('aside input, [role="separator"]')) return;
    if (form && formEl?.contains(target)) return;
    if (target?.closest('.sftp, .prompt') && mountEl.closest('.pane')?.contains(target)) return;
    if (form) formEl?.querySelector<HTMLInputElement>(profile.host && !profile.user ? '[name=user]' : '[name=host]')?.focus();
    else if (prompt) mountEl.parentElement?.querySelector<HTMLElement>('.prompt input, .prompt button')?.focus();
    else if (state === 'connecting') mountEl.focus({ preventScroll: true });
    else if (state === 'active' || finished) {
      if (mountEl.clientWidth && mountEl.clientHeight) fit?.fit();
      term?.focus();
    }
  }

  export function duplicate(): Profile {
    return { ...normalize(profile), id: linked };
  }

  function toggleFiles() {
    filesOpened = true;
    filesVisible = !filesVisible;
    if (!filesVisible && visible && focused) term?.focus();
  }

  export function canReconnect() {
    return status === 'active' || finished || (status === 'idle' && !!message && !!profile.host.trim() && !!profile.user.trim());
  }

  export function disconnect() {
    if (status !== 'idle') stop('', 'Отключено пользователем');
  }

  export function reconnect() {
    if (!canReconnect()) return;
    if (editing) {
      formEl.requestSubmit();
      return;
    }
    disconnect();
    start();
  }

  function saveCopy() {
    save({ ...normalize(profile), id: 0, saved: '', name: linked ? profile.name : profile.host.trim(),
      folderId: $library.folders.some(f => f.id === profile.folderId) ? profile.folderId : 0 }, stored => {
      if (editing) {
        if (stored.saved || endpoint(stored) !== address || stored.auth !== profile.auth || stored.keyPath !== profile.keyPath) {
          draft = freshDraft();
        }
        profile = { ...stored };
        savedTarget = loginTarget(stored);
      } else if (loginTarget(stored) === loginTarget(profile)) {
        profile = { ...profile, id: stored.id, name: stored.name };
        savedTarget = loginTarget(stored);
        if (status === 'active') refresh({ action: 'touch', id: stored.id });
      }
    }, editing ? draft : undefined);
  }

  function writeInput(bytes: Uint8Array) {
    if (status !== 'active' || !stream) return;
    if (bytes.length > 1024 * 1024) {
      message = 'Вставка больше 1 МБ отменена. Разделите текст на части.';
      return;
    }
    message = '';
    // Terminate rather than silently truncating input under extreme backpressure.
    if (stream.bufferedAmount + bytes.length > 1024 * 1024) {
      stop('Буфер ввода переполнен. Соединение закрыто.');
      return;
    }
    input(stream, bytes);
  }

  function canPaste() {
    return visible && focused && status === 'active' && !question && !pendingPaste &&
      stream?.readyState === WebSocket.OPEN && !document.querySelector('dialog[open], [role="menu"]');
  }

  function paste(text: string, forcePreview: boolean) {
    if (!text || !term || !stream || !canPaste()) return false;
    const check = inspectPaste(text, term.modes.bracketedPasteMode);
    if (check.tooLarge) {
      message = 'Вставка больше 1 МиБ отменена. Разделите текст на части.';
      return false;
    }
    if (forcePreview || check.preview) pendingPaste = { text, id: attempt, terminal: term, socket: stream };
    else term.paste(text);
    return true;
  }

  export function previewCommand(text: string) {
    return paste(text, true);
  }

  function finishPaste(text?: string) {
    const original = pendingPaste;
    pendingPaste = undefined;
    if (!original || !term || original.id !== attempt || original.terminal !== term ||
        original.socket !== stream || !canPaste()) return;
    if (text) {
      // Удалённая программа могла изменить режим терминала, пока открыт диалог.
      if (inspectPaste(text, term.modes.bracketedPasteMode).allowed) term.paste(text);
      else message = 'Текст не прошёл проверку. Вставка отменена.';
    }
    term.focus();
  }

  function resize() {
    if (!term) return;
    size = `${term.cols} × ${term.rows}`;
    if (status === 'active' && stream) {
      control(stream, { type: 'resize', cols: term.cols, rows: term.rows });
    }
  }

  function createTerminal(previous = '') {
    term?.dispose();
    mountEl.replaceChildren();
    term = new Terminal({
      cursorBlink: false, disableStdin: true,
      fontFamily: '"Cascadia Mono", Consolas, "DejaVu Sans Mono", monospace',
      fontSize: 15, scrollback: 2000,
      theme: terminalThemes[$theme]
    });
    fit = new FitAddon();
    term.loadAddon(fit);
    term.open(mountEl);
    term.onResize(resize);
    if (visible && mountEl.clientWidth && mountEl.clientHeight) fit.fit();
    resize();
    if (previous) term.write(previous);
    // onData включает и ответы терминала (например, DSR). Отсекаем
    // пользовательские события до xterm, а не ответы фонового сеанса.
    term.onData(data => {
      if (status !== 'active' || !stream) return;
      writeInput(encoder.encode(data));
    });
    term.onBinary(data => writeInput(Uint8Array.from(data, ch => ch.charCodeAt(0))));
  }

  onMount(() => {
    let frame = 0;
    const observer = new ResizeObserver(() => {
      if (!visible || !fit || frame) return;
      frame = requestAnimationFrame(() => {
        frame = 0;
        if (visible && mountEl.clientWidth && mountEl.clientHeight) fit?.fit();
      });
    });
    observer.observe(mountEl);
    const inputEvents = ['keydown', 'keypress', 'input', 'paste', 'compositionstart', 'compositionend', 'wheel', 'mousemove'];
    function guardInput(e: Event) {
      // Обе штатные точки входа xterm (textarea и корень) находятся ниже mountEl.
      if (e.type === 'paste') {
        e.preventDefault();
        e.stopImmediatePropagation();
        paste((e as ClipboardEvent).clipboardData?.getData('text/plain') ?? '', false);
        return;
      }
      if (visible && focused && !pendingPaste) return;
      if (e.type === 'wheel' && term?.buffer.active.type === 'normal' && term.modes.mouseTrackingMode === 'none') return;
      e.stopPropagation();
      if (e.type !== 'wheel') e.preventDefault();
    }
    for (const type of inputEvents) mountEl.addEventListener(type, guardInput, true);
    // xterm disables stdin after disconnect, not local navigation or selection.
    function endedKey(e: KeyboardEvent) {
      if (!visible || !focused || !finished || e.altKey || e.isComposing) return;
      if ((e.ctrlKey || e.metaKey) && e.code === 'KeyC' && term?.hasSelection()) {
        e.preventDefault();
        e.stopPropagation();
        navigator.clipboard.writeText(term.getSelection()).catch(() => warning = 'Не удалось скопировать выделение.');
        return;
      }
      if (e.ctrlKey || e.metaKey || e.shiftKey) return;
      if (e.key !== 'Enter' && e.key !== 'Escape') return;
      e.preventDefault();
      e.stopPropagation();
      if (e.repeat) return;
      if (e.key === 'Escape') onClose();
      else start();
    }
    mountEl.addEventListener('keydown', endedKey, true);
    if (!manual && initial?.user && initial.host) start();
    return () => {
      attempt++;
      for (const type of inputEvents) mountEl?.removeEventListener(type, guardInput, true);
      mountEl?.removeEventListener('keydown', endedKey, true);
      stream?.close();
      observer.disconnect();
      cancelAnimationFrame(frame);
      term?.dispose();
    };
  });

  function stop(reason = '', result = 'Сеанс завершён') {
    attempt++;
    pendingPaste = undefined;
    const old = stream;
    stream = undefined;
    old?.close();
    question = null;
    filesVisible = filesOpened = transferring = false;
    draft = freshDraft();
    warning = '';
    if (term) term.options.disableStdin = true;
    finished = !!lastAddress;
    lost = status === 'active' && !!reason;
    if (status === 'active') {
      duration = elapsed(started);
      outcome = lost ? 'Соединение потеряно' : result;
    } else if (reason) {
      outcome = 'Не удалось подключиться';
      override = true;
    }
    if (!finished) edit();
    status = 'idle';
    message = reason;
  }

  function edit() {
    term?.dispose();
    term = undefined;
    fit = undefined;
    message = '';
    finished = false;
    lastAddress = '';
    lost = false;
  }

  function answer(reply: object) {
    if (stream && question) control(stream, reply);
    if (question?.type === 'password' || question?.type === 'passphrase') draft = freshDraft();
    question = null;
  }

  async function start() {
    if (status !== 'idle') return;
    const id = ++attempt;
    message = '';
    lost = false;
    profile = normalize(profile);
    status = 'connecting';
    finished = false;
    await tick();
    if (id !== attempt) return;
    try {
      if (!term) createTerminal();
      else if (lastAddress) {
        // Drain the previous channel's queued output before taking its snapshot.
        const previous = term;
        await new Promise<void>(done => previous.write('', done));
        if (id !== attempt) return;
      }
      const socket = await openStream();
      if (id !== attempt) { socket.close(); return; }
      stream = socket;
      // xterm completes a batch of writes in one turn. Return its credits in
      // one message, even when the pane is hidden and not getting paint frames.
      let consumed = 0;
      const acknowledge = () => {
        if (++consumed !== 1) return;
        queueMicrotask(() => {
          if (id === attempt) control(socket, { type: 'ack', count: consumed });
          consumed = 0;
        });
      };
      socket.onopen = () => {
        if (id === attempt && term) control(socket, {
          mode: 'ssh', host: profile.host, user: profile.user, port: profile.port, cols: term.cols, rows: term.rows,
          auth: profile.auth, keyPath: profile.keyPath, mfa: profile.mfa,
          profileId: linked, override: override || !!draft.value || !!draft.scope
        });
      };
      socket.onmessage = ({ data }) => {
        if (id !== attempt || !term) return;
        const event = decode(data);
        if (event instanceof Uint8Array) {
          term.write(event, acknowledge);
        } else if (event.type === 'sftp' || event.type === 'sftpProgress') {
          files?.receive(event);
        } else if (event.type === 'error') {
          stop(event.message);
        } else if (event.type === 'ended') {
          stop('', event.code ? `Сеанс завершён · код ${event.code}` : 'Сеанс завершён');
        } else if (event.type === 'ready') {
          draft = freshDraft();
          override = false;
          if (lastAddress) createTerminal(history(term));
          lastAddress = address;
          started = Date.now();
          status = 'active';
          term.options.disableStdin = false;
          warning = event.warning;
          if (event.profileId) {
            const savedId = event.profileId;
            if (!linked) {
              profile = { ...profile, name: profile.host, id: savedId };
              savedTarget = loginTarget(profile);
            }
            refresh({ action: 'touch', id: savedId });
          }
          resize();
        } else if ((event.type === 'password' || event.type === 'passphrase') && draft.value) {
          control(socket, { [event.type]: draft.value, scope: draft.scope });
          draft = freshDraft();
        } else {
          question = event;
        }
      };
      socket.onclose = () => {
        if (id === attempt) stop(status === 'connecting' ? 'Подключение прервано. Повторите попытку.' : 'Канал SSH закрыт без подтверждения завершения.');
      };
      socket.onerror = () => { if (id === attempt) stop('Ошибка обмена с приложением.'); };
    } catch {
      if (id === attempt) stop('Не удалось открыть поток Wails. Запустите приложение из EXE.');
    }
  }
</script>

<section class="pane" class:grouped class:focused hidden={!visible} aria-label={editing ? 'Новое подключение' : title}>
  {#if grouped || !editing}
    <div class="toolbar" role="group" aria-label="Управление панелью" oncontextmenu={onMenu}
      style:--env-color={label?.color ?? 'transparent'}>
      {#if status === 'active'}<ShieldCheck size={17}/>{/if}
      {#if label}<EnvironmentBadge {label} />{/if}
      <button class="destination" {draggable} ondragstart={onDrag} ondragend={onDragEnd}
        aria-haspopup="menu" aria-label="Меню панели" onclick={onMenu}
        title={(editing ? title : address) + (draggable ? ' · Перетащите на другую вкладку' : '')}>
        <span class="truncate">{editing ? title : address}</span><ChevronDown size={13}/>
      </button>
      {#if !editing}
        {#if !linked}<button class="icon" aria-label="Сохранить сервер" title="Сохранить сервер" onclick={saveCopy}><BookmarkPlus size={16}/></button>{/if}
        {#if status === 'active'}
          <button class="files-toggle" aria-label="SFTP" aria-expanded={filesVisible} onclick={toggleFiles}
            title={filesVisible ? 'Свернуть панель файлов' : 'Открыть файлы сервера'}>
            <FolderOpen size={16}/><span class="action-label">SFTP</span>{#if transferring}<span class="indicator busy"></span>{/if}
          </button>
        {/if}
        {#if finished}
          <button onclick={edit}>Изменить</button>
        {:else}
          {@const action = status === 'active' ? 'Отключиться' : 'Отмена'}
          <button class="disconnect" title={action} aria-label={action} onclick={() => transferring ? onInterrupt() : disconnect()}>
            <LogOut size={15}/><span class="action-label">{action}</span>
          </button>
        {/if}
      {/if}
      {#if grouped}
        {@const zoomLabel = maximized ? 'Восстановить раскладку' : 'Развернуть панель'}
        <button class="icon" title="{zoomLabel} (Ctrl+Shift+Enter)" aria-label={zoomLabel} onclick={onMaximize}>
          {#if maximized}<Minimize2 size={15}/>{:else}<Maximize2 size={15}/>{/if}
        </button>
        <button class="icon" title="Закрыть панель" aria-label="Закрыть панель" onclick={onClose}><X size={16}/></button>
      {/if}
    </div>
  {/if}
  {#if editing}
    <div class="center">
      <form class="connect" bind:this={formEl} autocomplete="off" onsubmit={(e) => { e.preventDefault(); start(); }}>
        <h1><TerminalIcon size={26}/>Подключение по SSH</h1>
        <ConnectionFields bind:profile bind:draft linked={!!linked} />
        {#if message}<div class="error" role="alert">{message}</div>{/if}
        <div class="actions">
          <button type="button" onclick={saveCopy}><BookmarkPlus size={16}/>{linked ? 'Сохранить копию' : 'Сохранить'}</button>
          <button class="primary" type="submit" disabled={!profile.user.trim() || !profile.host.trim() || (profile.auth === 'key' && !profile.keyPath.trim())}>Подключиться<ArrowRight size={16}/></button>
        </div>
      </form>
    </div>
  {:else}
    {#if message && !finished}<div class="error" role="alert">{message}</div>{/if}
    {#if warning}<div class="error" role="alert">{warning}</div>{/if}
  {/if}
  <main class="term-host" class:finished hidden={editing}>
    <div class="term-mount" tabindex="-1" inert={!!question} bind:this={mountEl}></div>
    {#if question}
      <AuthPrompt {address} {question} {answer} scope={draft.scope} createsProfile={!linked} cancel={() => stop()} />
    {/if}
  </main>
  {#if status === 'active' && stream && filesOpened}
    <SftpPanel bind:this={files} {stream} profileId={bookmarkProfile} visible={filesVisible} bind:transferring onHide={toggleFiles}/>
  {/if}
  {#if finished}
    <div class="ended" class:lost class:failed={message && !lost}>
      <div role="status"><strong>{#if lost}<Unplug size={16}/>{:else}<CircleStop size={16}/>{/if}{outcome}</strong> · {duration}
        {#if message}<div class="reason">{message}</div>{/if}
      </div>
      <button onclick={() => start()}><kbd>Enter</kbd>Подключиться снова</button>
      <button onclick={onClose}><kbd>Esc</kbd>Закрыть</button>
    </div>
  {/if}
  <footer>
    <span class:live={status === 'active'} role="status">
      {status === 'idle' ? (finished ? 'Сеанс завершён' : 'Нет подключения') : status === 'connecting' ? 'Подключение…' : 'SSH подключён'}
    </span>
    {#if !editing}<span class="truncate">{address}</span><span class="protocol">xterm-256color</span><span>UTF-8</span>{/if}
    <span>{editing ? `TermFlock ${__APP_VERSION__}${import.meta.env.MODE === 'portable' ? ' · Portable' : ''}` : size}</span>
  </footer>
</section>

{#if pendingPaste}
  <PasteDialog {address} {label} initial={pendingPaste.text}
    bracketed={pendingPaste.terminal.modes.bracketedPasteMode} finish={finishPaste}/>
{/if}

<style>
  .pane .toolbar .destination { min-width: 0; padding-inline: 3px; justify-content: start; color: var(--fg); }
  /* Полоса окружения лежит в верхнем отступе заголовка: геометрия не зависит от наличия метки. */
  .toolbar { box-shadow: inset 0 3px 0 var(--env-color); }
  .destination :global(svg) { flex: none; color: var(--muted); }
  .destination[draggable="true"] { cursor: grab; user-select: none; }
  .grouped .toolbar { padding: 4px 8px 4px 12px; gap: 4px; background: var(--bg-panel); }
  .grouped.focused .toolbar { background: var(--selected); }
  .pane.grouped.focused .toolbar .destination { color: var(--selected-fg); }
  .grouped .toolbar > :global(svg) { margin-right: 4px; }
  .grouped .toolbar button { padding-inline: 5px; }
  .grouped .term-host { padding: 8px 10px 6px; }
  .grouped .ended { padding: 6px 10px; overflow: auto; max-height: 45%; }
  .grouped > .error { overflow: auto; max-height: 25%; }
  @container pane (max-width: 600px) {
    .toolbar { padding-inline: 8px; gap: 3px; }
    .toolbar button { padding-inline: 5px; }
    .disconnect .action-label, footer .protocol, footer .protocol + span { display: none; }
    footer { gap: 10px; padding-right: 8px; }
    footer span:first-child { padding-inline: 8px; }
    footer span:last-child { margin-left: auto; }
  }
  @container pane (max-width: 420px) {
    .files-toggle .action-label, footer .truncate, footer span:nth-child(2):last-child { display: none; }
  }
  .toolbar .files-toggle[aria-expanded=true] { background: var(--selected); color: var(--accent); }
  .ended { border-top: 1px solid var(--border); padding: 12px 16px; background: var(--bg-panel);
    display: flex; align-items: center; gap: 10px; flex-wrap: wrap; font-size: 13px; }
  .ended > div { margin-right: auto; color: var(--secondary); min-width: 160px; flex: 1; }
  .ended strong { display: inline-flex; align-items: center; gap: 7px; vertical-align: middle; }
  .finished :global(.xterm-cursor) { background: transparent !important; box-shadow: none !important; color: inherit !important; }
  .ended.lost strong { color: var(--warning); }
  .ended.failed strong { color: var(--failure); }
  .reason { margin-top: 4px; overflow-wrap: anywhere; max-height: 65px; overflow: auto; }
  .ended button { font-size: 13px; height: 32px; }
</style>
