import Fuse from 'fuse.js';

export const api = '/dashboard/api';

export function filterFiles(files, query) {
  return query.trim() ? new Fuse(files, { keys: ['name'], ignoreLocation: true, shouldSort: false, threshold: 0.25 }).search(query.trim()).map(({ item }) => item) : files;
}

export function viewFromPath(path) {
  if (path.startsWith('/dashboard/files/')) return 'files';
  const view = path.slice('/dashboard/'.length);
  return ['queue', 'history', 'files'].includes(view) ? view : 'queue';
}

export function filesPath(dir) {
  return `/dashboard/files/${dir === '.' ? '' : dir.split('/').map(encodeURIComponent).join('/')}`;
}

export function directoryFromPath(path, fallback = '.') {
  if (!path.startsWith('/dashboard/files/')) return fallback;
  try { return path.slice('/dashboard/files/'.length).split('/').map(decodeURIComponent).join('/') || '.'; } catch { return '.'; }
}

export function readDirectory(storage) {
  try { return (storage ?? window.localStorage).getItem('upscaler.directory') || '.'; } catch { return '.'; }
}

export function saveDirectory(storage, dir) {
  try { (storage ?? window.localStorage).setItem('upscaler.directory', dir); } catch { /* Storage can be disabled. */ }
}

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
