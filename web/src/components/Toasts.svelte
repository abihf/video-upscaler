<script>
  let { notice, actionError, loadError, showLoadError, url, title, dismissNotice, dismissActionError, dismissLoadError } = $props();
</script>

<div class="toasts">
  {#if notice}
    <div class="toast">
      <span role="status">{notice}</span>
      <button type="button" aria-label="Dismiss notification" onclick={dismissNotice}>×</button>
    </div>
  {/if}
  {#if actionError}
    <div class="toast error">
      <span role="alert">{actionError}</span>
      <button type="button" aria-label="Dismiss error" onclick={dismissActionError}>×</button>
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
      <button type="button" aria-label="Dismiss loading error" onclick={dismissLoadError}>×</button>
    </div>
  {/if}
</div>
