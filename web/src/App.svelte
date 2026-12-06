<script>
  import { api, breadcrumbs, directoryFromPath, filesPath, filterFiles, jobStatus, listURL, readDirectory, request, saveDirectory, viewFromPath } from './dashboard.js';

  const views = [['queue', 'Queue'], ['history', 'History'], ['files', 'Files']];
  const formatDate = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' });
  const date = (seconds) => formatDate.format(seconds * 1000);
  const iso = (seconds) => new Date(seconds * 1000).toISOString();
  const wholeSeconds = (time) => (time ?? '').replace(/[.,]\d+$/, '');
  let view = $state(viewFromPath(window.location.pathname));
  let page = $state(1);
  let dir = $state(directoryFromPath(window.location.pathname, readDirectory()));
  let search = $state('');
  let filter = $state('');
  let filterTimer;
  let refresh = $state(0);
  let data = $state(null);
  let loadError = $state(null);
  let showLoadError = $state(false);
  let now = $state(0);
  let pending = $state('');
  let notice = $state('');
  let actionError = $state('');
  let noticeTimer;
  const crumbs = $derived(breadcrumbs(dir));
  const title = $derived(views.find(([id]) => id === view)[1]);
  const url = $derived(listURL(view, page, dir));

  // ponytail: the store returns up to 50 rows with no total; a full last page
  // can lead to an empty next page. Use server-side has-more metadata if added.
  const pageSize = 50;

  $effect(() => { saveDirectory(undefined, dir); });
  $effect(() => () => clearTimeout(noticeTimer));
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

  $effect(() => {
    const onPathChange = () => {
      const next = viewFromPath(window.location.pathname);
      if (next === 'files') dir = directoryFromPath(window.location.pathname, dir);
      if (view !== next) {
        view = next;
        page = 1;
      }
    };
    window.addEventListener('popstate', onPathChange);
    return () => window.removeEventListener('popstate', onPathChange);
  });

  function navigate(event) {
    const link = event.target.closest('a');
    if (!link || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey ||
        link.target || link.origin !== location.origin || !link.pathname.startsWith('/dashboard/') ||
        link.pathname.startsWith('/dashboard/api/')) return;
    event.preventDefault();
    history.pushState(null, '', link.href);
    window.dispatchEvent(new PopStateEvent('popstate'));
  }

  $effect(() => {
    const endpoint = url;
    const auto = view === 'queue';
    const reload = refresh;
    const controller = new AbortController();
    let fetching = false;
    let unauthorized = false;
    loadError = null;

    async function load() {
      if (fetching || unauthorized) return;
      fetching = true;
      try {
        const res = await request(endpoint, { signal: controller.signal, cache: 'no-store' });
        const json = await res.json();
        if (!controller.signal.aborted) {
          data = { ...json, endpoint, reload };
          loadError = null;
          now = Date.now() / 1000;
        }
      } catch (err) {
        if (!controller.signal.aborted) {
          if (!loadError || loadError.message !== err.message || loadError.status !== err.status) showLoadError = true;
          loadError = err;
          unauthorized = err.status === 401;
        }
      } finally {
        fetching = false;
      }
    }

    function loadVisible() {
      if (document.visibilityState === 'visible') load();
    }

    load();
    const poll = auto ? setInterval(loadVisible, 5000) : null;
    if (auto) document.addEventListener('visibilitychange', loadVisible);
    return () => {
      controller.abort();
      clearInterval(poll);
      if (auto) document.removeEventListener('visibilitychange', loadVisible);
    };
  });

  const current = $derived(data?.endpoint === url ? data : null);
  const loading = $derived(!loadError && current?.reload !== refresh);

  async function act(key, endpoint, options, message) {
    pending = key;
    clearTimeout(noticeTimer);
    notice = '';
    actionError = '';
    try {
      await request(endpoint, { method: 'POST', ...options });
      notice = message;
      noticeTimer = setTimeout(() => notice = '', 5000);
    } catch (err) {
      actionError = err.message;
    } finally {
      refresh++;
      pending = '';
    }
  }

  function cancel(job) {
    act(`job:${job.id}`, `${api}/jobs/${job.id}/cancel`, {}, `Cancellation requested for job #${job.id}.`);
  }

  function retry(job) {
    act(`retry:${job.id}`, `${api}/jobs/${job.id}/retry`, {}, `Retry queued for ${job.input}.`);
  }

  function enqueue(entry) {
    act(`file:${entry.path}`, `${api}/jobs`, {
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path: entry.path }),
    }, `Queued ${entry.name}.`);
  }
</script>

<main>
  <header>
    <h1>Video Upscaler</h1>
    <nav aria-label="Dashboard">
      {#each views as [id, label] (id)}
        <a class="nav-link" href={`/dashboard/${id}`} onclick={navigate} aria-current={view === id ? 'page' : undefined}>
          {label}
        </a>
      {/each}
    </nav>
  </header>

  <section aria-labelledby="view-title">
    <div class="heading">
      <h2 id="view-title">{title}</h2>
      {#if view === 'files'}
        <input class="file-filter" type="search" aria-label="Filter current folder" value={search} oninput={searchFiles} placeholder="Search files and folders" />
      {/if}
      <button type="button" onclick={() => refresh++} disabled={loading}>Refresh</button>
    </div>

    {#if view === 'files'}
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
    {/if}

    {#if !current && loading}<p role="status">Loading {title.toLowerCase()}…</p>{/if}

    {#if current && loadError?.status !== 401}
      {#if view === 'files'}
        <ul class="file-list">
          {#each filterFiles(current.files ?? [], filter) as entry (entry.path)}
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
                  <button type="button" aria-label={`Enqueue ${entry.name}`} disabled={loading || !!pending} onclick={() => enqueue(entry)}>
                    {pending === `file:${entry.path}` ? 'Enqueuing…' : 'Enqueue'}
                  </button>
                {/if}
              {/if}
            </li>
          {:else}
            <li class="file-row muted">{filter.trim() ? 'No matching files or folders.' : 'No media in this folder.'}</li>
          {/each}
        </ul>
      {:else}
        <ul>
          {#each current.jobs ?? [] as job (job.id)}
            {@const folder = job.input.substring(0, job.input.lastIndexOf('/'))}
            <li class="row">
              <div class="job">
                <strong>{#if folder}<a href={filesPath(folder)} onclick={navigate}>{folder}</a>{job.input.slice(folder.length)}{:else}{job.input}{/if}</strong>
                <div class="meta">
                  <span class="badge" data-status={job.status}>{jobStatus(job, now)}{job.status === 'running' && current.progress?.id === job.id && current.progress.percent != null ? ` · ${current.progress.percent}%` : ''}</span>
                  <span>#{job.id} · Attempt {job.attempt}</span>
                  {#if view === 'history' && job.finished}
                    <time datetime={iso(job.finished)}>Finished {date(job.finished)}</time>
                  {:else if job.status === 'queued' && job.attempt > 0 && job.due > now}
                    <time datetime={iso(job.due)}>Retry at {date(job.due)}</time>
                  {/if}
                  {#if job.status === 'running' && current.progress?.id === job.id}
                    <span>{current.progress.fps || '—'} FPS · {wholeSeconds(current.progress.time) || '—'} processed{current.progress.remaining ? ` · ~${current.progress.remaining} remaining` : ''}</span>
                  {/if}
                </div>
                {#if job.error}
                  {#if job.error.length > 160}
                    <details>
                      <summary>{job.error.slice(0, 160)}…</summary>
                      <p>{job.error}</p>
                    </details>
                  {:else}
                    <p class="job-error">{job.error}</p>
                  {/if}
                {/if}
              </div>
              {#if view === 'queue' && !job.cancel && !job.publishing}
                <button type="button" aria-label={`Cancel ${job.input}`} disabled={loading || !!pending} onclick={() => cancel(job)}>
                  {pending === `job:${job.id}` ? 'Cancelling…' : 'Cancel'}
                </button>
              {:else if view === 'history' && (job.status === 'failed' || job.status === 'cancelled')}
                <button type="button" aria-label={`Retry ${job.input}`} disabled={loading || !!pending} onclick={() => retry(job)}>
                  {pending === `retry:${job.id}` ? 'Retrying…' : 'Retry'}
                </button>
              {/if}
            </li>
          {:else}
            <li class="row muted">No jobs on this page.</li>
          {/each}
        </ul>
        <nav class="pagination" aria-label={`${title} pages`}>
          <button type="button" disabled={loading || page === 1} onclick={() => page--}>Previous</button>
          <span>Page {page}</span>
          <button type="button" disabled={loading || (current.jobs?.length ?? 0) < pageSize} onclick={() => page++}>Next</button>
        </nav>
      {/if}
    {:else if view !== 'files' && page > 1}
      <nav class="pagination" aria-label={`${title} pages`}>
        <button type="button" onclick={() => page--}>Previous</button>
        <span>Page {page}</span>
      </nav>
    {/if}
  </section>
</main>

<div class="toasts">
  {#if notice}
    <div class="toast">
      <span role="status">{notice}</span>
      <button type="button" aria-label="Dismiss notification" onclick={() => notice = ''}>×</button>
    </div>
  {/if}
  {#if actionError}
    <div class="toast error">
      <span role="alert">{actionError}</span>
      <button type="button" aria-label="Dismiss error" onclick={() => actionError = ''}>×</button>
    </div>
  {/if}
  {#if loadError && showLoadError}
    <div class="toast error">
      <span role="alert">
        {#if loadError.status === 401}
          <a href={url} target="_blank" rel="noopener noreferrer">Sign in (opens a new tab)</a>,
          then return here and refresh.
        {:else}
          Could not load {title.toLowerCase()}: {loadError.message}
        {/if}
      </span>
      <button type="button" aria-label="Dismiss loading error" onclick={() => showLoadError = false}>×</button>
    </div>
  {/if}
</div>
