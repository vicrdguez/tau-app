import { fork, spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, rm } from "node:fs/promises";
import { join, resolve } from "node:path";
import { shapedLink } from "./tools/bench-link-http.mjs";

const [kind, n, ...programs] = process.argv.slice(2);
const project = ["projects", "live", "reconnect"].includes(kind);
if ((!project && !["small", "large", "switch", "switch-xl"].includes(kind)) ||
    !/^[1-9]\d*$/.test(n) || programs.length === 0 ||
    (kind === "live" && (n !== "1" || programs.length !== 1))) {
  throw Error("usage: node run.mjs CASE TRIALS DESKTOP_OR_PHONE_BINARY ... (live: one trial and one binary per host)");
}
const fixture = project ? "bench-projects-server" :
  kind === "small" ? "small" : kind === "switch-xl" ? "xl" : "bench-link-server";
const dir = await mkdtemp(join(import.meta.dirname, "host-"));
const env = { ...process.env, HOME: dir, TMPDIR: dir,
  XDG_CONFIG_HOME: join(dir, "config"), XDG_DATA_HOME: join(dir, "data"),
  XDG_CACHE_HOME: join(dir, "cache"), XDG_STATE_HOME: join(dir, "state") };
const child = fork(new URL(`./tools/${fixture}.mjs`, import.meta.url),
  [dir, ...(project ? ["32", "1"] : [])], {
    cwd: dir, env,
    execArgv: process.env.TRACE === "1" ? ["--import", new URL("./trace.mjs", import.meta.url).href] : [],
  });
const exited = once(child, "exit");
const receive = (command) => {
  const message = once(child, "message", { signal: AbortSignal.timeout(30_000) });
  if (command) child.send(command);
  return Promise.race([
    message.then(([data]) => data),
    exited.then(([code, signal]) => { throw Error(`fixture exited (${signal ?? code})`); }),
  ]);
};
let relay;
try {
  const data = await receive();
  if (kind === "live") await receive("release-text");
  const target = data.target ?? { project: "p000", conversation: data.rows.p000[0].conversation };
  if (!project) relay = await shapedLink(data.url);
  for (let i = 0; i < Number(n); i++) {
    for (const program of programs) {
      console.log(kind, program, i + 1);
      const proc = spawn(resolve(program), ["-test.v", "-test.run=^TestSpeed$", "-test.timeout=18s"], {
        cwd: dir, stdio: "inherit", env: { ...env, KIND: kind, URL: relay?.url ?? data.url,
          TOKEN: data.token ?? data.tokens[0], ID: String(target.conversation), PROJECT: target.project },
      });
      const [status, signal] = await once(proc, "exit");
      if (status !== 0) throw Error(`${kind} ${program} trial ${i + 1} failed (${signal ?? status})`);
      if (project) {
        const sample = await receive("snapshot");
        console.log("COUNTERS", JSON.stringify(sample.requests), "peakStreams", sample.peakStreams);
      }
    }
  }
} finally {
  await relay?.close();
  if (child.connected) child.disconnect();
  await exited;
  await rm(dir, { recursive: true, force: true });
}
