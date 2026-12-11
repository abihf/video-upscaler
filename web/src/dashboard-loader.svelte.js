import { request } from './dashboard.js';

// Call during component initialization so $effect is owned by that component.
export function createDashboardLoader({ getURL, isQueue, getRefresh }) {
  let data = $state(null);
  let loadError = $state(null);
  let showLoadError = $state(false);
  let now = $state(0);
  const current = $derived(data?.endpoint === getURL() ? data : null);
  const loading = $derived(!loadError && current?.reload !== getRefresh());

  $effect(() => {
    const endpoint = getURL();
    const auto = isQueue();
    const reload = getRefresh();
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

  return {
    get current() { return current; },
    get loading() { return loading; },
    get now() { return now; },
    get loadError() { return loadError; },
    get showLoadError() { return showLoadError; },
    dismissLoadError() { showLoadError = false; },
  };
}
