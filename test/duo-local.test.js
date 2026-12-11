import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { runDuo } from '../src/duo.js';
import { runLocalStage } from '../src/duoLocal.js';
import { parseDuoCommand } from '../src/duoRoles.js';

async function fixture(t, replies) {
  const cwd = await fs.mkdtemp(path.join(os.tmpdir(), 'duo-local-test-'));
  const requests = [];
  const server = http.createServer(async (req, res) => {
    let raw = '';
    for await (const chunk of req) raw += chunk;
    requests.push(JSON.parse(raw));
    const reply = replies.shift();
    res.setHeader('Content-Type', 'application/json');
    res.end(JSON.stringify({ done: true, message: { content: JSON.stringify(reply) } }));
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  t.after(async () => {
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    await fs.rm(cwd, { recursive: true, force: true });
  });
  return { cwd, config: { ollamaHost: 'http://127.0.0.1:' + server.address().port, numCtx: 4096 }, requests };
}

test('Duo CLI passes role selectors and preserves the rest of a multi-line goal', () => {
  assert.deepEqual(parseDuoCommand('sprint --reviewer claude --architect ollama/team/coder:8b 작업\n두 번째 줄'),
    { name: 'duo_sprint', args: { reviewer: 'claude', architect: 'ollama/team/coder:8b', goal: '작업\n두 번째 줄' } });
  assert.deepEqual(parseDuoCommand('plan 기본'), { name: 'duo_plan', args: { goal: '기본' } });
  assert.throws(() => parseDuoCommand('plan --architect ollama 요청'), /모델명/);
  assert.throws(() => parseDuoCommand('plan --reviewer codex --reviewer claude 요청'), /옵션/);
});

test('two local models inspect, edit only their files and independently review final contents', async t => {
  const state = await fixture(t, [
    { status: 'OK', report: 'architect a; reviewer b', architectFiles: ['a.txt'], reviewerFiles: ['b.txt'] },
    { status: 'OK', report: 'split accepted', architectFiles: ['a.txt'], reviewerFiles: ['b.txt'] },
    { status: 'INSPECT', paths: ['a.txt'] },
    { status: 'OK', report: 'update a', writes: [{ path: 'a.txt', content: 'alpha' }] },
    { status: 'OK', report: 'add b', writes: [{ path: 'b.txt', content: 'bravo' }] },
    { status: 'APPROVED', report: 'read a and b on disk' },
    { status: 'APPROVED', report: 'checked both' },
  ]);
  await fs.writeFile(path.join(state.cwd, 'a.txt'), 'old');
  const report = await runDuo('duo_sprint', { goal: 'two files', architect: 'ollama/local:first', reviewer: 'ollama/local:second' }, state);
  assert.deepEqual(state.requests.map(r => r.model), ['local:first','local:second','local:first','local:first','local:second','local:second','local:first']);
  assert.deepEqual(await Promise.all(['a.txt','b.txt'].map(f => fs.readFile(path.join(state.cwd, f), 'utf8'))), ['alpha','bravo']);
  assert.match(report, /최종 교차 리뷰 · ollama\/local:first[\s\S]*VERDICT: APPROVED/);
  const final = state.requests.at(-1);
  assert.equal(final.format.properties.writes, undefined);
  assert.match(final.messages.at(-1).content, /"content":"alpha"/);
  assert.match(final.messages.at(-1).content, /"content":"bravo"/);
});

test('local stages reject read-only writes, writes outside the assignment, and uninspected replacements', async t => {
  const write = { status: 'OK', report: 'updated', writes: [{ path: 'existing.txt', content: 'new' }] };
  const f = await fixture(t, [write, write, write, { status: 'BLOCKED', report: 'needs a shell' }]);
  await fs.writeFile(path.join(f.cwd, 'existing.txt'), 'preserve');
  const opts = { ...f, model: 'local', prompt: 'task', role: 'architect' };
  await assert.rejects(runLocalStage({ ...opts, access: 'read' }), /허용되지/);
  await assert.rejects(runLocalStage({ ...opts, access: 'edit', allowedFiles: ['other.txt'] }), /담당 파일/);
  await assert.rejects(runLocalStage({ ...opts, access: 'edit', allowedFiles: ['existing.txt'] }), /다시 확인/);
  await assert.rejects(runLocalStage({ ...opts, access: 'read' }), /needs a shell/);
  assert.equal(await fs.readFile(path.join(f.cwd, 'existing.txt'), 'utf8'), 'preserve');
});

test('mixed roles forward the selected model to its provider in either direction; duplicate local sessions have separate roles', async () => {
  for (const [architect, reviewer, expected] of [
    ['ollama/gemma:4b', 'codex/cloud-model', [['ollama','gemma:4b'],['codex','cloud-model']]],
    ['claude', 'ollama/llama:8b', [['claude',undefined],['ollama','llama:8b']]],
    ['ollama/same', 'ollama/same', [['ollama','same'],['ollama','same']]],
  ]) {
    const calls = [];
    await runDuo('duo_plan', { goal: 'plan', architect, reviewer }, { run: async (p, o) => {
      calls.push([p, o.model, o.role]); return { text: 'plan\nDUO_STATUS: OK' };
    } });
    assert.deepEqual(calls, expected.map((pair, i) => [...pair, i === 0 ? 'architect' : 'reviewer']));
  }
});

test('a mixed sprint with no usable plan stops before the first edit', async () => {
  const calls = [];
  await assert.rejects(runDuo('duo_sprint', { goal: 'task', architect: 'ollama/gemma', reviewer: 'codex' }, {
    run: async (p, opts) => { calls.push(opts.access); return { text: 'no paths\nDUO_STATUS: OK' }; },
  }), /DUO_FILES/);
  assert.deepEqual(calls, ['read', 'read']);
});

test('a native partner changing the other role\'s file stops a mixed sprint', async t => {
  const f = await fixture(t, []);
  await assert.rejects(runDuo('duo_sprint', { goal: 'split', architect: 'codex', reviewer: 'ollama/local' }, {
    ...f, run: async (_provider, opts) => {
      if (opts.access === 'edit') await fs.writeFile(path.join(f.cwd, 'review.txt'), 'unexpected');
      return { text: 'DUO_FILES: {"architect":["src/"],"reviewer":["review.txt"]}\nDUO_STATUS: OK' };
    },
  }), /architect.*범위 밖.*review.txt/);
});
