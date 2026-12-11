<script>
  import { api, filesPath, jobStatus, listURL } from '../dashboard.js';
  import { createDashboardLoader } from '../dashboard-loader.svelte.js';
  import { createDashboardActions } from '../dashboard-actions.svelte.js';
  import Toasts from './Toasts.svelte';

  let { view, navigate } = $props();

  const title = $derived(view === 'history' ? 'History' : 'Queue');
  let page = $state(1);
  let refresh = $state(0);
  const url = $derived(listURL(view, page, '.'));
  const loader = createDashboardLoader({ getURL: () => url, isQueue: () => view === 'queue', getRefresh: () => refresh });
  const actions = createDashboardActions(() => refresh++);
  const current = $derived(loader.current);
  const loading = $derived(loader.loading);
  const loadError = $derived(loader.loadError);
  const showList = $derived(current && loadError?.status !== 401);
  const pending = $derived(actions.pending);

  const formatDate = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' });
  const date = (seconds) => formatDate.format(seconds * 1000);
  const iso = (seconds) => new Date(seconds * 1000).toISOString();
  const wholeSeconds = (time) => (time ?? '').replace(/[.,]\d+$/, '');

  // ponytail: the store returns up to 50 rows with no total; a full last page
  // can lead to an empty next page. Use server-side has-more metadata if added.
  const pageSize = 50;

  function cancel(job) {
    actions.act(`job:${job.id}`, `${api}/jobs/${job.id}/cancel`, {}, `Cancellation requested for job #${job.id}.`);
  }

  function retry(job) {
    actions.act(`retry:${job.id}`, `${api}/jobs/${job.id}/retry`, {}, `Retry queued for ${job.input}.`);
  }
</script>

<section aria-labelledby="view-title">
  <div class="heading">
    <h2 id="view-title">{title}</h2>
    <button type="button" onclick={() => refresh++} disabled={loading}>Refresh</button>
  </div>

  {#if !current && loading}<p role="status">Loading {title.toLowerCase()}…</p>{/if}

  {#if showList}
    <ul>
      {#each current.jobs ?? [] as job (job.id)}
        {@const folder = job.input.substring(0, job.input.lastIndexOf('/'))}
        <li class="row">
          <div class="job">
            <strong>{#if folder}<a href={filesPath(folder)} onclick={navigate}>{folder}</a>{job.input.slice(folder.length)}{:else}{job.input}{/if}</strong>
            <div class="meta">
              <span class="badge" data-status={job.status}>{jobStatus(job, loader.now)}{job.status === 'running' && current.progress?.id === job.id && current.progress.percent != null ? ` · ${current.progress.percent}%` : ''}</span>
              <span>#{job.id} · Attempt {job.attempt}</span>
              {#if view === 'history' && job.finished}
                <time datetime={iso(job.finished)}>Finished {date(job.finished)}</time>
              {:else if job.status === 'queued' && job.attempt > 0 && job.due > loader.now}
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
  {:else if page > 1}
    <nav class="pagination" aria-label={`${title} pages`}>
      <button type="button" onclick={() => page--}>Previous</button>
      <span>Page {page}</span>
    </nav>
  {/if}
</section>

<Toasts
  notice={actions.notice}
  actionError={actions.actionError}
  {loadError}
  showLoadError={loader.showLoadError}
  {url}
  {title}
  dismissNotice={actions.dismissNotice}
  dismissActionError={actions.dismissActionError}
  dismissLoadError={loader.dismissLoadError}
/>
