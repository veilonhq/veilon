import { test } from 'node:test';
import assert from 'node:assert/strict';
import { MutationObserver, QueryClient, QueryObserver } from '@tanstack/query-core';
import { alreadyDeleted, settleNodeDeleted } from '../src/lib/nodeDelete.ts';

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
type Row = { id: number };

// The server keeps the node until the DELETE commits (it first resets the
// node's agent); a list poll read before the commit answers after the delete.
async function run(onSuccess: (qc: QueryClient, id: number) => unknown) {
  let rows: Row[] = [{ id: 1 }, { id: 2 }];
  const qc = new QueryClient();
  const key = ['nodes'];
  const obs = new QueryObserver<Row[]>(qc, {
    queryKey: key,
    queryFn: async () => {
      const snap = rows.slice();
      await sleep(60);
      return snap;
    },
  });
  const un = obs.subscribe(() => {});
  await sleep(90);
  const m = new MutationObserver<unknown, Error, number>(qc, {
    mutationFn: async (id) => {
      await sleep(30);
      rows = rows.filter((x) => x.id !== id);
    },
    onSuccess: (_r, id) => onSuccess(qc, id),
  });
  const p = m.mutate(1);
  await sleep(10);
  void obs.refetch(); // a poll during the delete
  await p;
  await sleep(150);
  const ids = qc.getQueryData<Row[]>(key)?.map((x) => x.id);
  un();
  qc.clear();
  return ids;
}

test('old cache update: a poll from before the delete put the node back', async () => {
  const ids = await run((qc, id) => qc.setQueryData<Row[]>(['nodes'], (o) => o?.filter((x) => x.id !== id)));
  assert.deepEqual(ids, [1, 2]);
});

test('settleNodeDeleted keeps the deleted node out', async () => {
  const ids = await run((qc, id) => settleNodeDeleted(qc, ['nodes'], id));
  assert.deepEqual(ids, [2]);
});

test('a 404 not_found on delete counts as already deleted', () => {
  assert.equal(alreadyDeleted({ status: 404, code: 'not_found' }), true);
  assert.equal(alreadyDeleted({ status: 409, code: 'main_port_conflict' }), false);
  assert.equal(alreadyDeleted({ status: 404, code: 'http_404' }), false);
  assert.equal(alreadyDeleted(null), false);
});
