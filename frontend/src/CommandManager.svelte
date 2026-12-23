<script lang="ts">
  import { tick } from 'svelte';
  import { ArrowLeft, Folder, Pencil, Plus, Search, ShieldAlert, Terminal, Trash2, X } from '@lucide/svelte';
  import { collection } from './collections';
  import {
    blank, commandProblem, emptyValues, errorText, fill, folderNames, folderOf, folderProblem, groupCommands, matches,
    nameProblem, normalize, parameters, segments, templateProblem, type Command
  } from './commands';

  // App решает, что делать с текстом: показать подтверждение вставки или
  // вставить его. Вызов синхронный, сразу после закрытия диалога; false — отказ.
  export let preview: (text: string) => boolean;
  // В выбранной панели есть активный сеанс SSH. Без него команды редактируются,
  // но «Предпросмотр» недоступен.
  export let canInsert: boolean;

  type Mode = 'list' | 'run' | 'edit';
  let dialog: HTMLDialogElement;
  let searchInput: HTMLInputElement;
  let listEl: HTMLDivElement;
  let mode: Mode = 'list';
  let commands: Command[] = [];
  let current: Command | undefined;
  // Значения параметров — только в памяти и до закрытия диалога.
  let args: Record<string, string> = emptyValues([]);
  let draft: Command = blank();
  let query = '';
  let loading = false, busy = false, deleting = false;
  let loadError = '', error = '', notice = '';
  let sequence = 0, generation = 0;
  // В тексте шаблона Svelte не разбирает «{{» внутри выражения — берём константой.
  const parameterExample = '{{имя}}';

  $: groups = groupCommands(commands, query);
  $: folders = folderNames(commands);
  $: params = current ? parameters(current.text) : [];
  $: template = segments(current?.text ?? '');
  $: filled = fill(current?.text ?? '', args);
  // Форма поясняет проблему заполненного поля; пустые поля называет общая проверка.
  $: nameIssue = draft.name.trim() ? nameProblem(draft.name) : '';
  $: folderIssue = draft.folder.trim() ? folderProblem(draft.folder) : '';
  $: textIssue = draft.text.trim() ? templateProblem(draft.text) : '';
  $: draftNames = parameters(draft.text);
  $: ready = !commandProblem(draft);

  // Поля команды — только свои; папки может не быть в ответе backend.
  function accept(items: Command[]): Command[] {
    return items.map(command => ({ id: command.id, name: command.name, folder: folderOf(command), text: command.text }));
  }

  async function load() {
    const id = ++sequence;
    loading = true;
    loadError = '';
    try {
      const data = await collection<Command>('commands', { action: 'list' });
      if (id === sequence) commands = accept(Array.isArray(data.items) ? data.items : []);
    } catch (e) {
      if (id === sequence) loadError = errorText(e);
    } finally {
      if (id === sequence) loading = false;
    }
  }

  // Поля пересоздаются при смене режима ({#key}) — фокус после обновления DOM.
  async function focusField(selector: string, select = false) {
    await tick();
    const input = dialog.querySelector<HTMLInputElement>(selector);
    if (select) input?.select();
    else input?.focus();
  }

  function resetValues() {
    args = emptyValues([]);
    draft = blank();
    sequence++;
    commands = [];
    query = '';
  }

  export function open() {
    if (!dialog || dialog.open) return;
    mode = 'list';
    query = '';
    error = notice = loadError = '';
    current = undefined;
    deleting = false;
    resetValues();
    dialog.showModal();
    void load();
    void focusField('[name=search]');
  }

  // Значения не переносятся на другую команду.
  function run(command: Command) {
    current = command;
    args = emptyValues(parameters(command.text));
    notice = '';
    mode = 'run';
    generation++;
    // Без параметров фокус на «Предпросмотр»: Enter по кнопке — явное действие.
    void focusField('.params input, .foot .primary');
  }

  function edit(command: Command) {
    args = emptyValues([]);
    draft = { ...command };
    deleting = false;
    error = '';
    mode = 'edit';
    generation++;
    void focusField('[name=name]', true);
  }

  async function back() {
    const returnTo = current?.id;
    mode = 'list';
    error = notice = '';
    current = undefined;
    args = emptyValues([]);
    await tick();
    const row = returnTo ? listEl?.querySelector<HTMLButtonElement>(`[data-id="${returnTo}"] button.row-main`) : undefined;
    (row ?? searchInput)?.focus();
  }

  // Сохранённая команда должна быть видна: сбрасываем поиск, который её скрывает.
  function reveal(id: number) {
    if (!commands.some(c => c.id === id && matches(c, query))) query = '';
    void tick().then(() => listEl?.querySelector(`[data-id="${id}"]`)?.scrollIntoView({ block: 'nearest' }));
  }

  async function submit() {
    if (busy || (!deleting && !ready)) return;
    busy = true;
    error = '';
    try {
      const data = await collection<Command>('commands', deleting
        ? { action: 'delete', id: draft.id }
        : { action: 'save', ...normalize(draft) });
      const saved = deleting ? 0 : data.savedId ?? draft.id;
      // Новый список берём из ответа; если backend его не вернул — перечитываем.
      if (Array.isArray(data.items)) commands = accept(data.items);
      else await load();
      deleting = false;
      await back();
      if (saved) reveal(saved);
    } catch (e) {
      error = errorText(e);
    } finally {
      busy = false;
    }
  }

  function send() {
    if (busy || !canInsert || filled.problem) return;
    const text = filled.text;
    // Подтверждение вставки открывает App: наш диалог закрываем до вызова.
    args = emptyValues([]);
    dialog.close();
    let accepted = false, failed = false;
    try { accepted = preview(text) === true; } catch { failed = true; }
    if (accepted) return;
    // Отказ: значения уже очищены при закрытии, причину показываем в менеджере.
    notice = failed
      ? 'Команда не отправлена: не удалось открыть предпросмотр. Значения параметров очищены — введите их заново.'
      : 'Команда не отправлена: предпросмотр отклонён. Значения параметров очищены — введите их заново.';
    dialog.showModal();
    void focusField('.params input, .foot .primary');
  }

  function clearSearch() {
    query = '';
    searchInput?.focus();
  }

  // Список: Enter в поиске открывает первую команду, стрелки ходят по строкам.
  function listKey(e: KeyboardEvent) {
    if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey || e.isComposing) return;
    const rows = [...(listEl?.querySelectorAll<HTMLButtonElement>('button.row-main') ?? [])];
    if (e.target === searchInput) {
      if (e.key === 'Enter') {
        const first = groups[0]?.items[0];
        if (first) { e.preventDefault(); run(first); }
      } else if (e.key === 'ArrowDown' && rows.length) {
        e.preventDefault();
        rows[0].focus();
      }
      return;
    }
    const step = e.key === 'ArrowDown' ? 1 : e.key === 'ArrowUp' ? -1 : 0;
    if (!step && e.key !== 'Home' && e.key !== 'End') return;
    if (!rows.length) return;
    e.preventDefault();
    // Фокус на карандаше: строка та же, что у соседней кнопки команды.
    const active = document.activeElement;
    const row = active instanceof Element ? active.closest('.row') : null;
    let index = rows.indexOf(active as HTMLButtonElement);
    if (index < 0 && row) index = rows.findIndex(r => r.closest('.row') === row);
    if (e.key === 'Home') rows[0].focus();
    else if (e.key === 'End') rows[rows.length - 1].focus();
    else if (index < 0) rows[step > 0 ? 0 : rows.length - 1].focus();
    else if (index + step < 0) searchInput?.focus();
    else rows[Math.min(index + step, rows.length - 1)].focus();
  }
</script>

<dialog class="manager" bind:this={dialog} aria-label="Менеджер команд" onclose={() => { if (!dialog.open) resetValues(); }}
  oncancel={e => { if (busy) e.preventDefault(); }}>
  <div class="head">
    <h2>
      {#if mode === 'list'}<Terminal size={18}/><span>Менеджер команд</span>
      {:else if mode === 'run' && current}<Terminal size={18}/><span class="truncate">{current.name}</span>
      {:else if deleting}<span>Удалить команду?</span>
      {:else}<Terminal size={18}/><span>{draft.id ? 'Изменить команду' : 'Новая команда'}</span>{/if}
    </h2>
    {#if mode === 'list'}
      <button type="button" class="btn" title="Новая команда" disabled={loading} onclick={() => edit(blank())}><Plus size={16}/>Новая команда</button>
    {/if}
    <button type="button" class="icon" title="Закрыть (Esc)" aria-label="Закрыть" disabled={busy} onclick={() => dialog.close()}>
      <X size={17}/>
    </button>
  </div>

  {#if mode === 'list'}
    <div class="page">
      <div class="tools">
        <div class="find">
          <Search size={16}/>
          <input name="search" bind:this={searchInput} placeholder="Поиск по командам" aria-label="Поиск по командам"
            autocomplete="off" spellcheck="false" bind:value={query} onkeydown={listKey}/>
          {#if query}
            <button type="button" class="icon" title="Очистить поиск" aria-label="Очистить поиск" onclick={clearSearch}><X size={15}/></button>
          {/if}
        </div>
      </div>
      {#if loadError}
        <div class="error" role="alert">{loadError}<button type="button" class="btn" onclick={() => void load()}>Повторить</button></div>
      {/if}
      <div class="list" bind:this={listEl} aria-busy={loading}>
        {#each groups as group (group.folder)}
          <div class="group" role="group" aria-label={group.folder || 'Без папки'}>
            <div class="group-head" aria-hidden="true">
              <Folder size={14}/><span class="truncate">{group.folder || 'Без папки'}</span><small>{group.items.length}</small>
            </div>
            {#each group.items as command (command.id)}
              <div class="row" data-id={command.id}>
                <button type="button" class="row-main" title={command.text} onclick={() => run(command)} onkeydown={listKey}>
                  <span class="name truncate">{command.name}</span>
                  <code class="snippet truncate">{command.text}</code>
                </button>
                <button type="button" class="icon pencil" title="Изменить команду" aria-label={'Изменить команду ' + command.name}
                  onclick={() => edit(command)} onkeydown={listKey}><Pencil size={14}/></button>
              </div>
            {/each}
          </div>
        {:else}
          {#if loading && !commands.length}
            <p class="empty">Загрузка…</p>
          {:else if !loadError}
            <p class="empty">{query.trim() ? 'Команды не найдены' : 'Нет сохранённых команд'}</p>
          {/if}
        {/each}
      </div>
    </div>
  {:else if mode === 'run' && current}
    {#key generation}
      {@const command = current}
      <div class="page">
        <div class="body">
          {#if notice}<div class="notice" role="status">{notice}</div>{/if}
          <div class="meta">
            {#if command.folder}<span class="folder" title={command.folder}><Folder size={12}/><span class="truncate">{command.folder}</span></span>{/if}
            <span class="spacer"></span>
            <button type="button" class="link" onclick={() => edit(command)}><Pencil size={13}/>Изменить команду</button>
          </div>
          <div class="block">
            <span class="caption">Шаблон</span>
            <code class="template">{#if template.problem}{command.text}{:else}{#each template.segments as segment, i (i)}<span class:parameter={segment.parameter}>{segment.parameter ? '{{' + segment.text + '}}' : segment.text}</span>{/each}{/if}</code>
          </div>
          {#if params.length}
            <div class="params" role="group" aria-label="Параметры">
              <div class="caption" aria-hidden="true">Параметры</div>
              {#each params as name (name)}
                <label><code>{name}</code><input name={'param-' + name} autocomplete="off" spellcheck="false" autocapitalize="none"
                  aria-invalid={filled.invalid.includes(name)} aria-describedby="command-problem" bind:value={args[name]}/></label>
              {/each}
            </div>
            <p class="hint">Значения — буквы, цифры и . _ / : - @, без пробелов. Они не сохраняются и очищаются при закрытии.</p>
          {/if}
          <div class="block">
            <span class="caption">Итог команды</span>
            <code class="text">{#each filled.parts as part, i (i)}<span class:value={part.value}>{part.text}</span>{/each}</code>
          </div>
          {#if filled.problem}<p class="problem" id="command-problem">{filled.problem}</p>{/if}
          <p class="hint">Текст передаётся в выбранную панель без Enter.</p>
          {#if !canInsert}
            <p class="hint">В выбранной панели нет активного сеанса SSH — вставка недоступна, редактировать команды можно.</p>
          {/if}
        </div>
        <div class="foot">
          <button type="button" class="btn" disabled={busy} onclick={back}><ArrowLeft size={15}/>Назад</button>
          <button type="button" class="primary" disabled={busy || !canInsert || !!filled.problem} onclick={send}>Предпросмотр</button>
        </div>
      </div>
    {/key}
  {:else}
    {#key generation}
      <form class="page" autocomplete="off" onsubmit={e => { e.preventDefault(); void submit(); }}>
        <div class="body">
          {#if deleting}
            <p class="target"><Terminal size={16}/><span class="truncate">{draft.name}</span>
              {#if draft.folder.trim()}<span class="folder"><Folder size={12}/>{draft.folder.trim()}</span>{/if}</p>
            <p class="hint">Команда удалится без возможности восстановления.</p>
          {:else}
            <label>Название
              <input name="name" maxlength="160" required placeholder="Например, Логи контейнера" bind:value={draft.name}
                aria-invalid={!!nameIssue}/>
            </label>
            {#if nameIssue}<p class="problem">{nameIssue}</p>{/if}
            <label>Папка
              <input name="folder" maxlength="160" list="command-folders" placeholder="Без папки" bind:value={draft.folder}
                aria-invalid={!!folderIssue}/>
            </label>
            <datalist id="command-folders">
              {#each folders as name (name)}<option value={name}></option>{/each}
            </datalist>
            {#if folderIssue}<p class="problem">{folderIssue}</p>{/if}
            {#if folders.length}
              <div class="chips" role="group" aria-label="Существующие папки">
                <button type="button" class="chip" aria-pressed={!draft.folder.trim()} onclick={() => draft.folder = ''}>Без папки</button>
                {#each folders as name (name)}
                  <button type="button" class="chip" aria-pressed={draft.folder.trim() === name} onclick={() => draft.folder = name}>
                    <Folder size={12}/>{name}</button>
                {/each}
              </div>
            {/if}
            <label>Шаблон
              <input name="text" class="mono" maxlength="8192" required spellcheck="false" autocapitalize="none"
                placeholder={'Например: docker logs --tail {{n}} {{имя}}'} bind:value={draft.text} aria-invalid={!!textIssue}/>
            </label>
            {#if textIssue}
              <p class="problem">{textIssue}</p>
            {:else if draftNames.length}
              <p class="hint">Параметры: {draftNames.map(name => '{{' + name + '}}').join(', ')} — значения вводятся при запуске и не сохраняются.</p>
            {:else}
              <p class="hint">Параметры записываются как {parameterExample} — значения вводятся при запуске и не сохраняются.</p>
            {/if}
            <p class="warning"><ShieldAlert size={15}/><span>Шаблон хранится открытым текстом. Не записывайте в него пароли, ключи и другие секреты.</span></p>
          {/if}
          {#if error}<div class="error" role="alert">{error}</div>{/if}
        </div>
        <div class="foot">
          {#if deleting}
            <button type="button" class="btn" disabled={busy} onclick={() => { deleting = false; error = ''; }}>Отмена</button>
            <button type="button" class="danger" disabled={busy} onclick={submit}>Удалить</button>
          {:else}
            {#if draft.id}
              <button type="button" class="icon remove" title="Удалить" aria-label="Удалить команду" disabled={busy}
                onclick={() => { deleting = true; error = ''; }}><Trash2 size={17}/></button>
            {/if}
            <button type="button" class="btn" disabled={busy} onclick={back}>Отмена</button>
            <button type="submit" class="primary" disabled={busy || !ready}>Сохранить</button>
          {/if}
        </div>
      </form>
    {/key}
  {/if}
</dialog>

<style>
  /* Ширина до 760px, остальное — внутренняя прокрутка: работает и в узком окне. */
  dialog.manager {
    /* Токены темы проекта; пока их нет — производные от шести основных переменных. */
    --cm-field: var(--field, var(--bg));
    --cm-edge: var(--edge, color-mix(in srgb, var(--border) 50%, var(--muted)));
    --cm-hover: var(--hover, color-mix(in srgb, var(--fg) 9%, transparent));
    --cm-strong: var(--strong, var(--fg));
    --cm-danger: var(--failure, #fe8f8f);
    --cm-danger-text: var(--error-fg, #ffbaba);
    --cm-value: color-mix(in srgb, var(--accent) 18%, transparent);
    width: min(760px, calc(100vw - 24px));
    max-height: calc(100vh - 24px);
    padding: 0;
    border-color: var(--cm-edge);
    background: var(--bg-panel);
    color: var(--fg);
  }
  /* Колонка — только у открытого диалога: закрытый браузер прячет через display. */
  dialog.manager[open] { display: flex; flex-direction: column; }

  /* Поля, кнопки и строки — на переменных обеих тем. */
  .manager input { background: var(--cm-field); border-color: var(--cm-edge); color: var(--fg); }
  .manager .btn { background: var(--cm-field); border-color: var(--cm-edge); color: var(--fg); }
  .manager button.icon:enabled:hover { background: var(--cm-hover); color: var(--cm-strong); }

  .head { display: flex; align-items: center; gap: 10px; flex: none; min-width: 0; padding: 12px 14px 12px 18px; border-bottom: 1px solid var(--border); }
  .head h2 { flex: 1; min-width: 0; margin: 0; }
  .head h2 span { min-width: 0; }
  .head .btn { height: 32px; font-size: 13px; flex: none; }

  .page { display: flex; flex-direction: column; flex: 1 1 auto; min-height: 0; }
  .body { flex: 1 1 auto; min-height: 0; overflow: auto; padding: 16px 18px 18px; scrollbar-width: thin; }
  .foot { display: flex; align-items: center; justify-content: flex-end; gap: 8px; flex: none; padding: 12px 14px 14px 18px; border-top: 1px solid var(--border); }
  .foot .btn, .foot .primary, .foot .danger { height: 34px; }
  .foot .primary { padding-inline: 20px; }

  .tools { flex: none; padding: 12px 14px 10px 18px; }
  .find { display: flex; align-items: center; gap: 9px; height: 34px; padding: 0 3px 0 10px; border: 1px solid var(--cm-edge); border-radius: 6px; background: var(--cm-field); }
  .find:focus-within { border-color: var(--accent); }
  .find input { flex: 1; min-width: 0; height: 100%; padding: 0; border: none; background: transparent; font-size: 13px; }
  .find input:focus { outline: none; }
  .find :global(svg) { flex: none; color: var(--muted); }

  .list { flex: 1 1 auto; min-height: 0; overflow: auto; padding: 0 10px 8px; scrollbar-width: thin; }
  .group-head { position: sticky; top: 0; z-index: 1; display: flex; align-items: center; gap: 7px; padding: 10px 8px 5px; background: var(--bg-panel); color: var(--muted); font-size: 12px; font-weight: 600; }
  .group-head :global(svg) { flex: none; }
  .group-head small { margin-left: auto; font-weight: 400; }
  .row { display: flex; align-items: center; gap: 2px; padding-right: 4px; border-radius: 5px; }
  .row:hover, .row:focus-within { background: var(--cm-hover); }
  .row-main { flex: 1; min-width: 0; display: grid; grid-template-columns: minmax(150px, 32%) minmax(0, 1fr); align-items: center; gap: 12px; height: 38px; padding: 0 8px; border: none; background: transparent; color: var(--fg); font-size: 14px; text-align: left; justify-content: start; }
  .row-main .name { font-weight: 600; }
  .row-main .snippet, .mono { font: 13px Consolas, monospace; }
  .row-main .snippet { color: var(--muted); }
  .row:not(:hover, :focus-within) .pencil { opacity: .5; }
  .empty { margin: 0; padding: 30px 16px; text-align: center; color: var(--muted); font-size: 13px; }
  .page > .error { flex: none; margin: 0 14px 0 18px; }
  .page > .error .btn { height: 28px; margin-left: 10px; font-size: 13px; }

  .notice { margin-bottom: 14px; padding: 10px 12px; border-left: 3px solid var(--accent); background: var(--cm-field); color: var(--fg); font-size: 13px; line-height: 1.5; }
  .meta { display: flex; align-items: center; gap: 8px; margin-bottom: 10px; min-width: 0; }
  .folder { display: inline-flex; align-items: center; gap: 5px; max-width: 50%; padding: 1px 8px; border: 1px solid var(--border); border-radius: 10px; color: var(--muted); font-size: 12px; }
  .folder :global(svg) { flex: none; }
  .spacer { flex: 1; }
  .manager .link { height: 26px; padding: 0 4px; border: none; background: none; color: var(--muted); font-size: 13px; }
  .manager .link:enabled:hover { background: none; color: var(--fg); filter: none; }

  .block { margin-top: 16px; }
  .meta + .block { margin-top: 0; }
  .caption { display: block; margin-bottom: 5px; color: var(--muted); font-size: 12px; }
  .template, .text { display: block; padding: 10px 12px; border: 1px solid var(--cm-edge); border-radius: 6px; background: var(--cm-field); color: var(--fg); font: 13px Consolas, monospace; white-space: pre-wrap; overflow-wrap: anywhere; }
  .parameter { color: var(--accent); }
  .value { color: var(--accent); background: var(--cm-value); border-radius: 3px; }

  .params { display: grid; grid-template-columns: repeat(auto-fill, minmax(240px, 1fr)); gap: 12px 16px; margin-top: 16px; }
  .params .caption { grid-column: 1 / -1; margin-bottom: 0; }
  .params label code { justify-self: start; color: var(--accent); }
  .params input[aria-invalid='true'] { border-color: var(--cm-danger); }
  .problem { margin: 10px 0 0; color: var(--cm-danger-text); font-size: 13px; }
  .body .hint { margin: 10px 0 0; }
  .body > .error { margin-top: 16px; }

  .body label { margin-top: 14px; }
  .body > label:first-child { margin-top: 0; }
  .chips { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 8px; }
  .manager .chip { height: 26px; padding: 0 9px; gap: 5px; background: var(--cm-field); border: 1px solid var(--cm-edge); border-radius: 13px; color: var(--muted); font-size: 12px; }
  .manager .chip[aria-pressed='true'] { border-color: var(--accent); color: var(--accent); }
  .chip :global(svg) { flex: none; }
  .warning { display: flex; gap: 9px; align-items: start; margin: 14px 0 0; padding: 10px 12px; border: 1px solid var(--border); border-radius: 6px; background: var(--cm-field); color: var(--muted); font-size: 13px; line-height: 1.45; }
  .warning :global(svg) { flex: none; margin-top: 1px; color: var(--warning, var(--accent)); }

  .target { display: flex; align-items: center; gap: 9px; margin: 0; color: var(--fg); font-weight: 600; }
  .target > :global(svg) { flex: none; color: var(--accent); }
  .target .folder { max-width: none; font-weight: 400; }
  .target + .hint { margin-top: 10px; }

  @media (max-width: 620px) {
    .row-main { grid-template-columns: minmax(0, 1fr); gap: 1px; height: auto; padding-block: 7px; }
    .head { padding-inline: 12px; }
    .head h2 { font-size: 16px; }
    .tools, .body, .foot { padding-inline: 12px; }
  }
</style>
