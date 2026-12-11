import { request } from './dashboard.js';

// Call during component initialization so $effect is owned by that component.
export function createDashboardActions(onSettled) {
  let pending = $state('');
  let notice = $state('');
  let actionError = $state('');
  let noticeTimer;
  let mounted = true;

  $effect(() => () => {
    mounted = false;
    clearTimeout(noticeTimer);
  });

  async function act(key, endpoint, options, message) {
    pending = key;
    clearTimeout(noticeTimer);
    notice = '';
    actionError = '';
    try {
      await request(endpoint, { method: 'POST', ...options });
      if (!mounted) return;
      notice = message;
      noticeTimer = setTimeout(() => notice = '', 5000);
    } catch (err) {
      if (mounted) actionError = err.message;
    } finally {
      if (mounted) {
        onSettled();
        pending = '';
      }
    }
  }

  return {
    get pending() { return pending; },
    get notice() { return notice; },
    get actionError() { return actionError; },
    act,
    dismissNotice() {
      clearTimeout(noticeTimer);
      notice = '';
    },
    dismissActionError() { actionError = ''; },
  };
}
