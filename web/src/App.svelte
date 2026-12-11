<script>
  import { viewFromPath } from './dashboard.js';
  import FileBrowser from './components/FileBrowser.svelte';
  import JobList from './components/JobList.svelte';

  const views = [['queue', 'Queue'], ['history', 'History'], ['files', 'Files']];
  let pathname = $state(window.location.pathname);
  const view = $derived(viewFromPath(pathname));

  $effect(() => {
    const onPathChange = () => { pathname = window.location.pathname; };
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

  {#if view === 'files'}
    <FileBrowser {pathname} {navigate} />
  {:else}
    {#key view}
      <JobList {view} {navigate} />
    {/key}
  {/if}
</main>
