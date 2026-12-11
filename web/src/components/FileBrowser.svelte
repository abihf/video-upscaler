<script module>
  // Last folder shown in this page session. Survives FileBrowser remounts; storage may be disabled or stale.
  let lastDir = null;
</script>

<script>
  import { untrack } from 'svelte';
  import { api, breadcrumbs, directoryFromPath, filesPath, filterFiles, listURL, readDirectory, saveDirectory } from '../dashboard.js';
  import { createDashboardLoader } from '../dashboard-loader.svelte.js';
  import { createDashboardActions } from '../dashboard-actions.svelte.js';
  import Toasts from './Toasts.svelte';

  let { pathname, navigate } = $props();
  const title = 'Files';

  let dir = $state(untrack(() => directoryFromPath(pathname, lastDir ?? readDirectory())));
  let search = $state('');
  let filter = $state('');
  let filterTimer;
  let refresh = $state(0);
  const url = $derived(listURL('files', 1, dir));
  const loader = createDashboardLoader({ getURL: () => url, isQueue: () => false, getRefresh: () => refresh });
  const actions = createDashboardActions(() => refresh++);
  const current = $derived(loader.current);
  const loading = $derived(loader.loading);
  const loadError = $derived(loader.loadError);
  const showList = $derived(current && loadError?.status !== 401);
  const crumbs = $derived(breadcrumbs(dir));
  const entries = $derived(filterFiles(current?.files ?? [], filter));

  // Declared first so lastDir is current before the route effect reads it.
  $effect(() => { saveDirectory(undefined, dir); lastDir = dir; });
  // Reads only pathname (lastDir is a plain module variable), so it cannot loop on dir.
  $effect(() => {
    dir = directoryFromPath(pathname, lastDir ?? readDirectory());
  });
  $effect(() => {
    dir;
    clearTimeout(filterTimer);
    search = filter = '';
    return () => clearTimeout(filterTimer);
  });

  function searchFiles(event) {
    search = event.currentTarget.value;
    clearTimeout(filterTimer);
    filterTimer = setTimeout(() => filter = search, 250);
  }

  function enqueue(entry) {
    actions.act(`file:${entry.path}`, `${api}/jobs`, {
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path: entry.path }),
    }, `Queued ${entry.name}.`);
  }
</script>

<section aria-labelledby="view-title">
  <div class="heading">
    <h2 id="view-title">{title}</h2>
    <input class="file-filter" type="search" aria-label="Filter current folder" value={search} oninput={searchFiles} placeholder="Search files and folders" />
    <button type="button" onclick={() => refresh++} disabled={loading}>Refresh</button>
  </div>

  <nav aria-label="Folder breadcrumbs">
    <ol class="crumbs">
      {#each crumbs as crumb, i (crumb.path)}
        <li>
          {#if i === crumbs.length - 1}
            <span aria-current="location">{crumb.name}</span>
          {:else}
            <a href={filesPath(crumb.path)} onclick={navigate}>{crumb.name}</a>
          {/if}
        </li>
      {/each}
    </ol>
  </nav>

  {#if showList}
    <ul class="file-list">
      {#each entries as entry (entry.path)}
        <li class="file-row">
          {#if entry.dir}
            <a class="folder-link" href={filesPath(entry.path)} onclick={navigate}>
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round" aria-hidden="true">
                <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>
              </svg>
              <span>{entry.name}</span>
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="m9 6 6 6-6 6"/>
              </svg>
            </a>
          {:else}
            <span class="file-name">{entry.name}</span>
            {#if entry.state === 'upscaled'}
              <span class="badge">2160p exists</span>
            {:else if entry.state === 'ready'}
              <button type="button" aria-label={`Enqueue ${entry.name}`} disabled={loading || !!actions.pending} onclick={() => enqueue(entry)}>
                {actions.pending === `file:${entry.path}` ? 'Enqueuing…' : 'Enqueue'}
              </button>
            {/if}
          {/if}
        </li>
      {:else}
        <li class="file-row muted">{filter.trim() ? 'No matching files or folders.' : 'No media in this folder.'}</li>
      {/each}
    </ul>
  {/if}

  {#if !current && loading}<p role="status">Loading {title.toLowerCase()}…</p>{/if}
</section>

<Toasts notice={actions.notice} actionError={actions.actionError} {loadError} showLoadError={loader.showLoadError} {url} {title} dismissNotice={actions.dismissNotice} dismissActionError={actions.dismissActionError} dismissLoadError={loader.dismissLoadError} />
