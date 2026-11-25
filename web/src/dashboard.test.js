import assert from 'node:assert/strict';
import { test } from 'node:test';
import { breadcrumbs, jobStatus, listURL } from './dashboard.js';

test('links to each folder without treating filenames as query parameters', () => {
  assert.deepEqual(breadcrumbs('.'), [{ name: 'Media root', path: '.' }]);
  assert.deepEqual(breadcrumbs('Shows A/Season & 1'), [
    { name: 'Media root', path: '.' },
    { name: 'Shows A', path: 'Shows A' },
    { name: 'Season & 1', path: 'Shows A/Season & 1' },
  ]);
  assert.equal(listURL('files', 1, 'Shows A/Season & 1'), '/dashboard/api/files?dir=Shows+A%2FSeason+%26+1');
  assert.equal(listURL('history', 2, '.'), '/dashboard/api/jobs?view=history&page=2');
});

test('distinguishes retry, cancellation pending, and publication from normal states', () => {
  const now = 1_000;
  assert.equal(jobStatus({ status: 'queued', attempt: 1, due: 1_005 }, now), 'Retry scheduled');
  assert.equal(jobStatus({ status: 'queued', attempt: 1, due: 1_000 }, now), 'Queued for retry');
  assert.equal(jobStatus({ status: 'running', cancel: true }, now), 'Cancellation pending');
  assert.equal(jobStatus({ status: 'running', publishing: true }, now), 'Publishing');
  assert.equal(jobStatus({ status: 'cancelled', cancel: true }, now), 'Cancelled');
  assert.equal(jobStatus({ status: 'succeeded' }, now), 'Succeeded');
});
