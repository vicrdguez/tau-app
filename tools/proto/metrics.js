window.MX = (() => {
  const { now: NOW, calls, local } = window.FX;
  const MIN = 60e3, HOUR = 60 * MIN;
  const R = {
    '1h': { b: MIN, n: 60, words: 'last hour', per: '1 min', refresh: 'every 10 s' },
    '24h': { b: 15 * MIN, n: 96, words: 'last 24 hours', per: '15 min', refresh: 'every minute' },
    '7d': { b: 2 * HOUR, n: 84, words: 'last 7 days', per: '2 h', refresh: 'every 5 min' },
  };
  const start = (r) => Math.floor(NOW / R[r].b) * R[r].b - (R[r].n - 1) * R[r].b;
  const catalogue = calls.telemetry.result.items.flatMap(({ source, schema }) =>
    Object.entries(schema.metrics).sort(([a], [b]) => a.localeCompare(b)).map(([name, def]) => ({ source, name, ...def })));
  const definition = (name) => catalogue.find((m) => m.name === name);
  const key = (id, ctx) => window.__keymap.binds.find((b) => b.id === id && b.ctx === ctx && b.mode === 'n').seq.replace('<leader>', '␣');

  function rows({ project, metric, range, filters = {} }) {
    const since = start(range);
    return (calls[`metrics ${project} ${metric}`]?.result?.items || []).filter((r) =>
      r.intervalMs >= since && r.intervalMs <= NOW && Object.entries(filters).every(([k, v]) => r.attributes[k] === v));
  }

  function rollup(chart) {
    const { b, n } = R[chart.range], since = start(chart.range);
    const buckets = () => Array.from({ length: n }, () => ({ count: 0, sum: 0, min: null, max: null }));
    const all = buckets(), groups = new Map();
    const merge = (bucket, row) => {
      bucket.min = bucket.count === 0 ? row.min : bucket.min == null || row.min == null ? null : Math.min(bucket.min, row.min);
      bucket.max = bucket.count === 0 ? row.max : bucket.max == null || row.max == null ? null : Math.max(bucket.max, row.max);
      bucket.sum = bucket.sum == null || row.sum == null ? null : bucket.sum + row.sum;
      bucket.count += row.count;
    };
    for (const row of rows(chart)) {
      const i = Math.floor((row.intervalMs - since) / b);
      merge(all[i], row);
      if (chart.by) {
        const value = row.attributes[chart.by] ?? 'not set';
        if (!groups.has(value)) groups.set(value, buckets());
        merge(groups.get(value)[i], row);
      }
    }
    return { all, groups };
  }

  return { NOW, MIN, HOUR, R, start, catalogue, definition, key, rows, rollup, pins: local.metrics.pins };
})();
