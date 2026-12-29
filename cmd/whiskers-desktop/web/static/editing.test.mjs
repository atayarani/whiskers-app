import assert from "node:assert/strict";
import test from "node:test";
import { initEditing } from "./editing.mjs";

function setup(answers) {
  const seen = { checks: 0, enabled: 0, reports: [], timers: new Map() };
  let id = 0;
  seen.start = initEditing({
    check: () => answers[seen.checks++]?.() ?? Promise.reject(new Error("down.")),
    enable: () => seen.enabled++,
    report: message => seen.reports.push(message),
    later: run => (seen.timers.set(++id, run), id),
    cancel: timer => seen.timers.delete(timer),
  });
  seen.tick = async () => {
    const [[timer, run]] = seen.timers;
    seen.timers.delete(timer);
    run();
    await new Promise(setImmediate);
  };
  return seen;
}
const yes = () => Promise.resolve({});
const no = () => Promise.reject(new Error("down."));

test("one answer enables editing without a message", async () => {
  const app = setup([yes]);
  await app.start();
  await app.start();
  assert.deepEqual([app.enabled, app.checks, app.reports.length, app.timers.size], [1, 1, 0, 0]);
});

test("editing appears after failed checks", async () => {
  const app = setup([no, no, yes]);
  await app.start();
  assert.equal(app.enabled, 0);
  await app.tick();
  await app.tick();
  assert.deepEqual([app.enabled, app.checks, app.reports.length, app.timers.size], [1, 3, 1, 0]);
});

test("the checks stop after one minute, and a reload starts them again", async () => {
  const app = setup([...Array(12).fill(no), yes]);
  await app.start();
  for (let i = 0; i < 11; i++) await app.tick();
  assert.deepEqual([app.enabled, app.checks, app.timers.size], [0, 12, 0]);
  assert.match(app.reports.at(-1), /Select ↻.*down\./);
  assert.equal(app.reports.length, 2);
  await app.start();
  assert.equal(app.enabled, 1);
});

test("a reload during a slow check does not start a second series", async () => {
  let slow;
  const app = setup([() => new Promise((_, reject) => { slow = reject; }), no, yes]);
  const first = app.start();
  await app.start();
  slow(new Error("timeout."));
  await first;
  assert.equal(app.timers.size, 1);
  await app.tick();
  assert.deepEqual([app.enabled, app.timers.size], [1, 0]);
});
