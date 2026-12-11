import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { describe, test } from 'node:test';
import { flushSync } from 'svelte';
import { compileModule } from 'svelte/compiler';

const srcDir = fileURLToPath(new URL('.', import.meta.url));
const loaderFile = resolve(srcDir, 'dashboard-loader.svelte.js');

// Compile a runes module and import it from a data URL. Relative and bare imports are rewritten to absolute URLs because data URLs have no base.
async function importCompiled(file, source) {
  const { js } = compileModule(source, { filename: file, generate: 'client' });
  const code = js.code.replace(/\b(from|import)(\s*)(['"])([^'"]+)\3/g, (match, keyword, space, quote, specifier) => {
    const url = specifier.startsWith('.') ? pathToFileURL(resolve(dirname(file), specifier)).href : import.meta.resolve(specifier);
    return `${keyword}${space}${quote}${url}${quote}`;
  });
  return import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`);
}

const harnessSource = `
export function mount(createDashboardLoader, initial) {
  const state = $state({ ...initial, refresh: 0 });
  let loader;
  const destroy = $effect.root(() => {
    loader = createDashboardLoader({
      getURL: () => state.url,
      isQueue: () => state.queue,
      getRefresh: () => state.refresh,
    });
  });
  return {
    get loader() { return loader; },
    set(patch) { Object.assign(state, patch); },
    refresh() { state.refresh++; },
    destroy,
  };
}`;

const { createDashboardLoader } = await importCompiled(loaderFile, await readFile(loaderFile, 'utf8'));
const { mount } = await importCompiled(resolve(srcDir, 'dashboard-loader.test-harness.svelte.js'), harnessSource);

const actionsHarnessSource = `
export function mountActions(createDashboardActions, onSettled) {
  let actions;
  const destroy = $effect.root(() => {
    actions = createDashboardActions(onSettled);
  });
  return { get actions() { return actions; }, destroy };
}`;

const { createDashboardActions } = await importCompiled(resolve(srcDir, 'dashboard-actions.svelte.js'), await readFile(resolve(srcDir, 'dashboard-actions.svelte.js'), 'utf8'));
const { mountActions } = await importCompiled(resolve(srcDir, 'dashboard-actions.test-harness.svelte.js'), actionsHarnessSource);

const queueURL = '/dashboard/api/jobs?view=queue&page=1';
const json = (status, body) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } });
const settle = async () => { for (let i = 0; i < 5; i++) await new Promise((resolve) => setImmediate(resolve)); };

// Each fetch stays pending until the test responds or the request is aborted.
function fakeFetch(t) {
  const calls = [];
  const original = globalThis.fetch;
  globalThis.fetch = (url, options) => new Promise((resolve, reject) => {
    calls.push({ url, options, signal: options.signal, respond: resolve });
    options.signal?.addEventListener('abort', () => reject(Object.assign(new Error('aborted'), { name: 'AbortError' })));
  });
  t.after(() => { globalThis.fetch = original; });
  return calls;
}

function fakeDocument(t) {
  const doc = Object.assign(new EventTarget(), { visibilityState: 'visible' });
  globalThis.document = doc;
  t.after(() => { delete globalThis.document; });
  return doc;
}

test('queue polls stop after 401 until an explicit refresh recovers, then cleanup stops polling', async (t) => {
  const doc = fakeDocument(t);
  const calls = fakeFetch(t);
  t.mock.timers.enable({ apis: ['setInterval'] });
  const view = mount(createDashboardLoader, { url: queueURL, queue: true });
  flushSync();
  assert.equal(calls.length, 1);
  assert.equal(view.loader.loading, true);

  calls[0].respond(json(200, { jobs: ['a'] }));
  await settle();
  assert.deepEqual(view.loader.current.jobs, ['a']);
  assert.equal(view.loader.loading, false);

  t.mock.timers.tick(5000);
  assert.equal(calls.length, 2);
  calls[1].respond(json(401, { error: 'Sign in again.' }));
  await settle();
  assert.equal(view.loader.loadError.status, 401);
  assert.equal(view.loader.showLoadError, true);
  assert.equal(view.loader.loading, false);

  t.mock.timers.tick(5000);
  doc.dispatchEvent(new Event('visibilitychange'));
  assert.equal(calls.length, 2, 'a 401 stops polling and visibility reloads');

  view.refresh();
  flushSync();
  assert.equal(calls.length, 3);
  assert.equal(view.loader.loadError, null);
  assert.equal(view.loader.loading, true);

  t.mock.timers.tick(5000);
  assert.equal(calls.length, 3, 'an in-flight refresh blocks overlapping polls');
  calls[2].respond(json(200, { jobs: ['b'] }));
  await settle();
  assert.deepEqual(view.loader.current.jobs, ['b']);
  assert.equal(view.loader.loading, false);

  t.mock.timers.tick(5000);
  assert.equal(calls.length, 4, 'exactly one poll timer after refresh');

  view.destroy();
  assert.equal(calls[3].signal.aborted, true, 'destroy aborts the in-flight request');
  t.mock.timers.tick(5000);
  doc.dispatchEvent(new Event('visibilitychange'));
  assert.equal(calls.length, 4, 'destroy clears the timer and visibility listener');
});

test('ignores a response for a URL that was replaced while in flight', async (t) => {
  const calls = fakeFetch(t);
  const view = mount(createDashboardLoader, { url: '/dashboard/api/files?dir=a', queue: false });
  flushSync();
  view.set({ url: '/dashboard/api/files?dir=b' });
  flushSync();
  assert.equal(calls.length, 2);
  assert.equal(calls[0].signal.aborted, true);

  calls[1].respond(json(200, { files: ['b'] }));
  await settle();
  assert.deepEqual(view.loader.current.files, ['b']);
  view.destroy();
});

describe('createDashboardActions', () => {
  test('a POST that finishes after its effect root is destroyed reloads, notifies, and schedules nothing', async (t) => {
    const calls = fakeFetch(t);
    const timeout = t.mock.method(globalThis, 'setTimeout', () => 0);
    const onSettled = t.mock.fn();
    const view = mountActions(createDashboardActions, onSettled);
    flushSync();

    const done = view.actions.act('enqueue', '/dashboard/api/enqueue', {}, 'Queued');
    assert.equal(calls.length, 1);
    assert.equal(calls[0].options.method, 'POST');
    view.destroy();

    calls[0].respond(new Response('', { status: 200 }));
    await done;
    await settle();
    assert.equal(onSettled.mock.callCount(), 0);
    assert.equal(view.actions.notice, '');
    assert.equal(view.actions.actionError, '');
    assert.equal(timeout.mock.callCount(), 0);
  });

  test('a mounted POST reports success once and schedules the notice timeout', async (t) => {
    const calls = fakeFetch(t);
    const timeout = t.mock.method(globalThis, 'setTimeout', () => 0);
    const onSettled = t.mock.fn();
    const view = mountActions(createDashboardActions, onSettled);
    flushSync();

    const done = view.actions.act('enqueue', '/dashboard/api/enqueue', {}, 'Queued');
    calls[0].respond(new Response('', { status: 200 }));
    await done;
    await settle();
    assert.equal(onSettled.mock.callCount(), 1);
    assert.equal(view.actions.notice, 'Queued');
    assert.equal(timeout.mock.callCount(), 1);
    assert.equal(timeout.mock.calls[0].arguments[1], 5000);
    view.destroy();
  });
});
