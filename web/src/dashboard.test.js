import assert from 'node:assert/strict';
import { test } from 'node:test';
import { breadcrumbs, directoryFromPath, filesPath, filterFiles, jobStatus, listURL, readDirectory, saveDirectory, viewFromPath } from './dashboard.js';

test('routes folder paths with special characters', () => {
  assert.equal(filesPath('Title/Season #1 & 2'), '/dashboard/files/Title/Season%20%231%20%26%202');
  assert.equal(directoryFromPath(filesPath('Title/Season #1 & 2')), 'Title/Season #1 & 2');
  assert.equal(viewFromPath('/dashboard/files/Title/S1'), 'files');
  assert.equal(directoryFromPath('/dashboard/files/'), '.');
  assert.equal(directoryFromPath('/dashboard/files', 'Title'), 'Title');
  assert.equal(directoryFromPath('/dashboard/files/%invalid'), '.');
});

test('fuzzy filters names in the current folder', () => {
  const files = [{ name: 'Railgun', dir: true }, { name: 'Other.mkv' }, { name: 'Episode 01.mkv' }];
  assert.deepEqual(filterFiles(files, ''), files);
  assert.deepEqual(filterFiles(files, 'railgn'), [files[0]]);
  assert.deepEqual(filterFiles(files, 'zzzzzzzz'), []);
  const episodes = [{ name: 'abc-S01E01-1080p.mkv' }, { name: 'abc-S01E02-1080p.mkv' }, { name: 'abc-S01E03-1080p.mkv' }];
  assert.deepEqual(filterFiles(episodes, 'e02'), [episodes[1]]);
});

test('chooses a dashboard view from the URL path', () => {
  assert.equal(viewFromPath('/dashboard/files'), 'files');
  assert.equal(viewFromPath('/dashboard/history'), 'history');
  assert.equal(viewFromPath('/dashboard/queue'), 'queue');
  assert.equal(viewFromPath('/dashboard/unknown'), 'queue');
  assert.equal(viewFromPath('/dashboard/'), 'queue');
});

test('remembers the current folder and tolerates unavailable storage', () => {
  const values = new Map();
  const storage = { getItem: (key) => values.get(key), setItem: (key, value) => values.set(key, value) };
  assert.equal(readDirectory(storage), '.');
  saveDirectory(storage, 'Shows/Season 1');
  assert.equal(readDirectory(storage), 'Shows/Season 1');
  const blocked = { getItem() { throw Error('blocked'); }, setItem() { throw Error('blocked'); } };
  assert.equal(readDirectory(blocked), '.');
  assert.doesNotThrow(() => saveDirectory(blocked, 'Shows'));
});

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
