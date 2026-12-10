import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StdioClientTransport } from '@modelcontextprotocol/sdk/client/stdio.js';
import { runDuo } from '../src/duo.js';
import { invocation } from '../src/providers.js';

test('Duo hands the actual plan and implementation to the next role', async () => {
  const calls = [];
  const run = async (provider, options) => {
    calls.push({ provider, ...options });
    return { text: 'report-' + calls.length };
  };
  const result = await runDuo('duo_sprint', { goal: 'Add a parser', reviewer: 'claude' }, { cwd: '/work', run });
  assert.deepEqual(calls.map((c) => [c.provider, c.access]), [
    ['antigravity', 'read'], ['claude', 'read'], ['antigravity', 'edit'], ['claude', 'edit'],
  ]);
  for (const [i, call] of calls.entries()) {
    assert.equal(call.cwd, '/work');
    assert.match(call.prompt, /Add a parser/);
    for (let j = 1; j <= i; j++) assert.ok(call.prompt.includes('report-' + j));
  }
  assert.match(result, /report-4/);
  calls.length = 0;
  await runDuo('duo_plan', { goal: 'Plan only' }, { run });
  assert.deepEqual(calls.map((c) => [c.provider, c.access]), [['antigravity', 'read'], ['codex', 'read']]);
});

test('Duo stops after a failed or cancelled stage and rejects duplicate roles', async () => {
  let count = 0;
  const run = async () => {
    if (++count === 3) throw new Error('login required');
    return { text: 'ok' };
  };
  await assert.rejects(runDuo('duo_sprint', { goal: 'task' }, { run }), /담당 구현.*login required[\s\S]*부분 변경/);
  assert.equal(count, 3);
  await assert.rejects(runDuo('duo_sprint', { goal: 'task' }, {
    run: async () => ({ text: 'DUO_BLOCKED: workspace unavailable' }),
  }), /workspace unavailable/);
  await assert.rejects(runDuo('duo_sprint', { goal: 'task', architect: 'codex' }, { run }), /서로 다른/);
  const ac = new AbortController();
  await assert.rejects(runDuo('duo_plan', { goal: 'task' }, {
    signal: ac.signal, run: async () => { ac.abort(); return { text: 'ok' }; },
  }), { name: 'AbortError' });
});

test('Duo is discoverable over stdio and rejects a caller-supplied workspace', async () => {
  const client = new Client({ name: 'test', version: '1' });
  const bin = fileURLToPath(new URL('../bin/ollacode.js', import.meta.url));
  await client.connect(new StdioClientTransport({ command: process.execPath, args: [bin, 'duo-mcp', '--root', process.cwd()] }));
  try {
    const tools = (await client.listTools()).tools;
    assert.deepEqual(tools.map((t) => t.name), ['duo_plan', 'duo_sprint']);
    assert.ok(tools[1].annotations.destructiveHint);
    const reply = await client.callTool({ name: 'duo_sprint', arguments: { goal: 'task', cwd: '/elsewhere' } });
    assert.equal(reply.isError, true);
  } finally { await client.close(); }
});

test('all providers pass arbitrary prompts over stdin and keep the model optional', () => {
  const prompt = 'echo "한글"\n--model other & value';
  for (const provider of ['codex', 'claude', 'antigravity']) {
    const { args, input } = invocation(provider, { access: 'model', prompt });
    assert.ok(!args.includes(prompt));
    assert.ok(!args.includes('--model'));
    assert.equal(provider === 'antigravity' ? JSON.parse(input).message.content : input, prompt);
    const select = invocation(provider, { access: 'model', prompt, model: 'chosen-model' });
    assert.equal(select.args[select.args.indexOf('--model') + 1], 'chosen-model');
  }
  // The native worker needs the user's Windows sandbox configuration to edit.
  assert.ok(!invocation('codex', { access: 'edit', prompt }).args.includes('--ignore-user-config'));
});

test('print mode uses the selected CLI for both sides of a real Ollacode tool call', (t) => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ollacode-cli-test-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const bin = path.join(root, 'bin');
  const executable = process.platform === 'win32'
    ? path.join(bin, 'node_modules', '@openai', 'codex', 'bin', 'codex.js') : path.join(bin, 'codex');
  fs.mkdirSync(path.dirname(executable), { recursive: true });
  fs.writeFileSync(executable, `#!/usr/bin/env node
let input = '';
process.stdin.setEncoding('utf8').on('data', (s) => { input += s; }).on('end', () => {
  const request = JSON.parse(input.trim().split('\\n').at(-1));
  const last = request.messages.at(-1);
  const reply = last.role === 'tool' ? { answer: 'observed ' + last.content.trim() } :
    { tool: 'read_file', arguments: { path: 'sample.txt' } };
  console.log(JSON.stringify({ type: 'item.completed', item: { type: 'agent_message', text: JSON.stringify(reply) } }));
  console.log(JSON.stringify({ type: 'turn.completed', usage: { input_tokens: 10, output_tokens: 4 } }));
});
`, { mode: 0o700 });
  fs.writeFileSync(path.join(root, 'sample.txt'), 'marker-42');
  const env = { ...process.env, USERPROFILE: root, HOME: root, OLLAMA_HOST: 'http://127.0.0.1:1' };
  for (const k of Object.keys(env)) if (k.toLowerCase() === 'path') delete env[k];
  env.PATH = [bin, path.dirname(process.execPath)].join(path.delimiter);
  const entry = fileURLToPath(new URL('../bin/ollacode.js', import.meta.url));
  const output = execFileSync(process.execPath, [entry, '--provider', 'codex', '--no-mcp'], {
    cwd: root, env, encoding: 'utf8', input: 'Read sample.txt', timeout: 15000,
  });
  assert.match(output, /observed[^\n]*marker-42/);
});
