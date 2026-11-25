export const api = '/dashboard/api';

export function listURL(view, page, dir) {
  return view === 'files'
    ? `${api}/files?${new URLSearchParams({ dir })}`
    : `${api}/jobs?${new URLSearchParams({ view, page })}`;
}

export function breadcrumbs(dir) {
  const root = { name: 'Media root', path: '.' };
  if (dir === '.') return [root];
  const parts = dir.split('/');
  return [root, ...parts.map((name, i) => ({ name, path: parts.slice(0, i + 1).join('/') }))];
}

export function jobStatus(job, now) {
  if (job.status === 'running') {
    if (job.cancel) return 'Cancellation pending';
    if (job.publishing) return 'Publishing';
  }
  if (job.status === 'queued' && job.attempt > 0) {
    return job.due > now ? 'Retry scheduled' : 'Queued for retry';
  }
  return job.status[0].toUpperCase() + job.status.slice(1);
}

export async function request(url, options) {
  const res = await fetch(url, { ...options, credentials: 'same-origin' });
  if (res.ok) return res;
  const detail = (res.headers.get('content-type') ?? '').includes('application/json')
    ? (await res.json().catch(() => null))?.error
    : (await res.text()).trim();
  throw Object.assign(new Error(detail || `Request failed (${res.status}).`), { status: res.status });
}
