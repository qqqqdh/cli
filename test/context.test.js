import assert from 'node:assert/strict';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { after, mock, test } from 'node:test';
import { contextMessages, estimatedTokens, excerpt } from '../src/context.js';

const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'ollacode-context-'));
after(() => fs.rmSync(profile, { recursive: true, force: true }));
const home = mock.method(os, 'homedir', () => profile);
const { Agent } = await import('../src/agent.js');
const { DEFAULT_CONFIG } = await import('../src/config.js');
const { newSession, saveSession, listSessions } = await import('../src/sessions.js');
home.mock.restore();

const user = (content) => ({role: 'user', content});
const assistant = (content) => ({role: 'assistant', content});
const tool = (name, content) => ({role: 'tool', tool_name: name, content});
const call = (...names) => ({role: 'assistant', content: '',
  tool_calls: names.map((name) => ({function: {name, arguments: {}}}))});
const signal = () => new AbortController().signal;

async function setup(t, respond, config = {}) {
  const bodies = [];
  const server = http.createServer(async (req, res) => {
    let raw = '';
    for await (const chunk of req) raw += chunk;
    const body = JSON.parse(raw);
    bodies.push(body);
    const reply = respond(body);
    if (reply === null) { res.writeHead(503); res.end('busy'); return; }
    res.end(JSON.stringify({message: reply, done: true, prompt_eval_count: 7, eval_count: 3}) + '\n');
  });
  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  t.after(() => { server.closeAllConnections(); return new Promise((r) => server.close(r)); });
  const agent = new Agent({config: {...DEFAULT_CONFIG, numCtx: 12000, showStats: false,
    ollamaHost: 'http://127.0.0.1:' + server.address().port, ...config}, cwd: profile,
    skills: {list: () => [], suggest: () => []}, mcp: {directTools: () => [], relevantTo: () => []}});
  return {agent, bodies};
}

test('short chats use one model call and keep the message intact', async (t) => {
  const {agent, bodies} = await setup(t, () => assistant('ok'));
  await agent.run('안녕하세요', signal());
  assert.equal(bodies.length, 1);
  assert.equal(bodies[0].messages.at(-1).content, '안녕하세요');
  assert.equal(agent.checkpoint, null);
});

test('summarizes a real tool result before the next inference, stores raw text and reuses the digest', async (t) => {
  const raw = 'row abcdefghijk\n'.repeat(150) + 'ERROR E_ID in parser.go:42';
  fs.writeFileSync(path.join(profile, 'parser.log'), raw);
  const {agent, bodies} = await setup(t, (body) => {
    if (!body.tools) return assistant('Parser validation failed.'); // The model omitted the actual error code.
    if (body.messages.at(-1).role === 'user' && body.messages.at(-1).content === 'read log') {
      return {role: 'assistant', tool_calls: [{function: {name: 'read_file', arguments: {path: 'parser.log'}}}]};
    }
    return assistant('done');
  }, {maxToolResultChars: 600});
  await agent.run('read log', signal());
  assert.equal(bodies.length, 3);
  assert.match(bodies[1].messages.at(-1).content, /ERROR E_ID/);
  assert.ok(bodies[1].messages.at(-1).content.length <= 300);
  assert.ok(bodies[1].options.num_predict <= 256);
  const outgoing = bodies[2].messages.at(-1);
  assert.equal(outgoing.tool_name, 'read_file');
  assert.match(outgoing.content, /도구 결과 요약/);
  assert.match(outgoing.content, /E_ID/);
  assert.ok(!('toolSummary' in outgoing));
  const savedTool = agent.messages.find((m) => m.role === 'tool');
  assert.match(savedTool.content, /row abcdefghijk/);
  assert.ok(savedTool.content.length > outgoing.content.length * 5);
  await agent.warm();
  assert.equal(bodies[3].messages.find((m) => m.role === 'tool').content, outgoing.content);
  await agent.run('continue', signal());
  assert.equal(bodies.length, 5);
  assert.equal(agent.stats.input, 28); // three main calls and one summarization
});

test('a long legacy session folds old turns, retains recent requests, and resumes without another summary', async (t) => {
  const {agent, bodies} = await setup(t, () => assistant('keep strict IDs and E_ID'), {numCtx: 2200});
  const session = newSession(profile, 'test');
  for (let i = 0; i < 16; i++) session.messages.push(user('stage ' + i), assistant('verify ID and source. '.repeat(35)));
  session.messages.push(user('CURRENT unchanged'));
  agent.restoreSession(session);
  const before = estimatedTokens(agent.messages);
  await agent.warm();
  assert.equal(bodies.length, 0);
  const active = await agent.prepareContext([], signal());
  assert.equal(bodies.length, 1);
  assert.deepEqual(active.at(-1), user('CURRENT unchanged'));
  assert.match(active[1].content, /keep strict IDs/);
  assert.ok(estimatedTokens(active) < before * 0.75);
  assert.ok(agent.messages.some((m) => m.content === 'stage 0'));
  saveSession({...session, messages: agent.messages, checkpoint: agent.checkpoint});
  agent.reset();
  agent.restoreSession(listSessions(profile).find((s) => s.id === session.id));
  assert.deepEqual(await agent.prepareContext([], signal()), active);
  assert.equal(bodies.length, 1);
  assert.ok(!JSON.stringify(bodies[0]).includes('CURRENT unchanged'));
});

test('compaction inside one user turn preserves the user request and the last complete multi-tool group', async (t) => {
  const {agent} = await setup(t, () => assistant('retained old rounds'), {numCtx: 1600});
  agent.messages = [{role: 'system', content: 'system'}, user('keep this exact request')];
  for (let i = 0; i < 18; i++) agent.messages.push(call('first', 'second'), tool('first', 'x'.repeat(450)), tool('second', 'round ' + i));
  const active = await agent.prepareContext([], signal());
  assert.ok(agent.checkpoint);
  assert.deepEqual(active[3], user('keep this exact request'));
  assert.deepEqual(active.slice(-3), agent.messages.slice(-3));
  for (let i = 4; i < active.length; i += 3) {
    assert.deepEqual(active[i].tool_calls.map((c) => c.function.name), active.slice(i + 1, i + 3).map((m) => m.tool_name));
  }
});

test('failed or empty summaries keep diagnostic excerpts; cancellation never stores a partial result', async (t) => {
  let empty = false;
  const {agent} = await setup(t, () => empty ? assistant('') : null, {maxToolResultChars: 600});
  const raw = 'head\n' + 'line\n'.repeat(350) + 'ERROR E_MIDDLE\n' + 'line\n'.repeat(350) + 'exit 1';
  for (const blank of [false, true]) {
    empty = blank;
    const result = await agent.summarizeTool('shell', raw, signal());
    assert.match(result, /원문 발췌/);
    assert.match(result, /E_MIDDLE/);
    assert.match(result, /exit 1/);
    assert.ok(result.length < 600);
  }
  agent.messages.push(user('read'), call('shell'), tool('shell', raw));
  const cancel = new AbortController();
  cancel.abort();
  await assert.rejects(agent.prepareContext([], cancel.signal), {name: 'AbortError'});
  assert.equal(agent.messages.at(-1).toolSummary, undefined);
});

test('an oversized current request stays verbatim; schemas and images contribute to the estimate', async (t) => {
  const {agent, bodies} = await setup(t, () => assistant('unused'), {numCtx: 800});
  const current = {...user('현재 질문'.repeat(700)), images: ['base64']};
  agent.messages.push(current);
  const tools = [{description: 'schema'.repeat(200)}];
  const active = await agent.prepareContext(tools, signal());
  assert.deepEqual(active.at(-1), current);
  assert.equal(bodies.length, 0);
  assert.ok(estimatedTokens(active, tools) > estimatedTokens(active));
  assert.deepEqual(contextMessages(agent.messages, {end: 999, summary: 'stale'}), agent.messages);
  assert.equal(excerpt('small', 100), 'small');
});

test('one large new result does not discard short prior turns and repeated reads reuse its summary', async (t) => {
  const {agent, bodies} = await setup(t, () => assistant('build complete'), {numCtx: 2200, maxToolResultChars: 600});
  agent.messages = [{role: 'system', content: 'test'}, user('previous request'), assistant('previous answer'),
    user('run build'), call('shell'), tool('shell', 'line\n'.repeat(12000))];
  const active = await agent.prepareContext([], signal());
  assert.equal(agent.checkpoint, null);
  assert.equal(bodies.length, 1);
  assert.deepEqual(active.slice(0, -1), agent.messages.slice(0, -1));
  assert.deepEqual(await agent.prepareContext([], signal()), active);
  assert.equal(bodies.length, 1);
});

test('subsequent compaction includes the earlier checkpoint; manual refocus can revisit originals', async (t) => {
  let count = 0;
  const {agent, bodies} = await setup(t, () => assistant('summary version ' + ++count), {numCtx: 1800});
  const addTurns = () => {
    for (let i = 0; i < 10; i++) agent.messages.push(user('Review marker ' + i), assistant('code found. '.repeat(80)));
    agent.messages.push(user('current'));
  };
  addTurns();
  await agent.prepareContext([], signal());
  const first = agent.checkpoint.end;
  addTurns();
  await agent.prepareContext([], signal());
  assert.ok(agent.checkpoint.end > first);
  assert.match(bodies[1].messages.at(-1).content, /summary version 1/);
  const rawCount = agent.messages.length;
  await agent.compact(signal(), 'decisions');
  assert.equal(agent.messages.length, rawCount);
  assert.equal(agent.checkpoint.end, rawCount);
  assert.match(bodies.at(-1).messages[0].content, /decisions/);
  assert.match(bodies.at(-1).messages[1].content, /Review marker 0/);
  agent.reset();
  assert.equal(agent.checkpoint, null);
});
