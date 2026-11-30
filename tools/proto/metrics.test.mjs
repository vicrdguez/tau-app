import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { runInNewContext } from 'node:vm';

const FX = JSON.parse(readFileSync(new URL('../../design/fixture.json', import.meta.url)));
const source = readFileSync(new URL('./metrics.js', import.meta.url), 'utf8');
const metrics = (fixture = FX, binds = []) => {
  const window = { FX: fixture, __keymap: { binds, contexts: {}, ex: {} } };
  runInNewContext(source, { window });
  return window.MX;
};

test('a pin uses its project, cut and range when rolling up rows', () => {
  const mx = metrics();
  const pin = FX.local.metrics.pins[0];
  const { all, groups } = mx.rollup(pin);
  assert.equal(all.reduce((sum, b) => sum + b.sum, 0), 38_400);
  assert.equal(groups.size, 5);
  assert.equal(all[50].count, 0, 'a gap is not a measurement');
  assert.ok(all.at(-1).count > 0, 'the current bucket is filling');
  const weekly = mx.rollup({ ...pin, range: '7d', filters: {} }).all;
  assert.equal(weekly.reduce((sum, b) => sum + b.sum, 0), 1_240_000);
  const peak = (Date.UTC(2026, 10, 13, 12) - mx.start('7d')) / mx.R['7d'].b;
  assert.equal(weekly[peak].sum, 76_500);
  assert.equal(Math.max(...weekly.map((b) => b.sum)), 76_500);
});

test('a nonfinite measurement poisons the bucket even when finite rows share it', () => {
  const fixture = structuredClone(FX);
  const chart = fixture.local.metrics.pins[2];
  const rows = fixture.calls[`metrics ${chart.project} ${chart.metric}`].result.items;
  const unknown = rows.find((r) => r.sum === null);
  rows.push({ ...unknown, intervalMs: unknown.intervalMs + 10_000, count: 1, sum: 50, min: 50, max: 50 });
  const { all } = metrics(fixture).rollup(chart);
  const buckets = all.filter((b) => b.sum === null);
  assert.equal(buckets.length, 1);
  assert.equal(buckets[0].count, unknown.count + 1);
  assert.equal(buckets[0].min, null);
  assert.equal(buckets[0].max, null);
});

test('the rendered chart action reads its binding from the key table', () => {
  const mx = metrics(FX, [{ id: 'chart.pin', mode: 'n', ctx: 'chart', seq: '<leader>mz' }]);
  assert.equal(mx.key('chart.pin', 'chart'), '␣mz');
});
