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

test('Duo hands the actual plan and implementation to the next role', async (t) => {
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), 'duo-handoff-'));
  t.after(() => fs.rmSync(cwd, { recursive: true, force: true }));
  const calls = [];
  const run = async (provider, options) => {
    calls.push({ provider, ...options });
    if (options.access === 'edit') fs.writeFileSync(path.join(cwd, provider + '.txt'), 'work');
    return { text: 'report-' + calls.length + '\n' + (calls.length >= 4 ? 'VERDICT: APPROVED' : 'DUO_STATUS: OK') };
  };
  const result = await runDuo('duo_sprint', { goal: 'Add a parser', reviewer: 'claude' }, { cwd, run });
  assert.deepEqual(calls.map((c) => [c.provider, c.access]), [
    ['antigravity', 'read'], ['claude', 'read'], ['antigravity', 'edit'], ['claude', 'edit'], ['antigravity', 'read'],
  ]);
  for (const [i, call] of calls.entries()) {
    assert.equal(call.cwd, cwd);
    assert.match(call.prompt, /Add a parser/);
    for (let j = 1; j <= i; j++) assert.ok(call.prompt.includes('report-' + j));
  }
  assert.match(result, /report-5/);
  calls.length = 0;
  await runDuo('duo_plan', { goal: 'Plan only' }, { run });
  assert.deepEqual(calls.map((c) => [c.provider, c.access]), [['antigravity', 'read'], ['codex', 'read']]);
});

test('Duo stops after a failed or cancelled stage and rejects duplicate roles', async (t) => {
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), 'duo-error-'));
  t.after(() => fs.rmSync(cwd, { recursive: true, force: true }));
  let count = 0;
  const run = async () => {
    if (++count === 3) throw new Error('login required');
    return { text: 'DUO_STATUS: OK' };
  };
  await assert.rejects(runDuo('duo_sprint', { goal: 'task' }, { run, cwd }), /담당 구현.*login required[\s\S]*부분 변경/);
  assert.equal(count, 3);
  await assert.rejects(runDuo('duo_sprint', { goal: 'task' }, {
    run: async () => ({ text: '**DUO_BLOCKED**: workspace unavailable' }),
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
if(process.argv.includes('--help')){
 console.log('--model --json --sandbox --ephemeral');
 process.exit(0);
}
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


test('a reviewer who makes no change uses four stages, and an unverified sprint fails', async t => {
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), 'duo-verify-'));
  t.after(() => fs.rmSync(cwd, { recursive: true, force: true }));
  const file = path.join(cwd, 'README.md');
  fs.writeFileSync(file, 'v1');
  async function sprint({ edit, verdict }) {
    let calls = 0;
    const run = async () => {
      calls++;
      if (calls === 3 && edit) fs.writeFileSync(file, 'v2');
      if (calls === 4) { fs.writeFileSync(file, fs.readFileSync(file)); return { text: verdict }; }
      return { text: 'DUO_STATUS: OK' };
    };
    await runDuo('duo_sprint', { goal: 'Update the README' }, { cwd, run });
    return calls;
  }
  assert.equal(await sprint({ edit: true, verdict: 'VERDICT: APPROVED' }), 4);
  await assert.rejects(sprint({ edit: false, verdict: 'VERDICT: APPROVED' }), /작업 폴더의 변경/);
  await assert.rejects(sprint({ edit: false, verdict: '**DUO_BLOCKED**: missing output' }), /missing output/);
  await assert.rejects(sprint({ edit: false, verdict: 'VERDICT: ALREADY_SATISFIED' }), /검증 결과/);
  assert.equal(await sprint({ edit: false, verdict: 'CHECK: README.md contains v2\nVERDICT: ALREADY_SATISFIED' }), 4);
});

test('a rejection of the final edits propagates as an incomplete sprint', async t => {
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), 'duo-final-review-'));
  t.after(() => fs.rmSync(cwd, { recursive: true, force: true }));
  let count = 0;
  const run = async (provider, options) => {
    count++;
    if (count === 4) {
      fs.writeFileSync(path.join(cwd, 'review.txt'), 'pending');
      return { text: 'VERDICT: APPROVED' };
    }
    if (count === 5) {
      assert.equal(options.access, 'read');
      assert.match(options.prompt, /review\.txt/);
      return { text: 'Checks failed\nVERDICT: CHANGES_REQUESTED' };
    }
    return { text: 'DUO_STATUS: OK' };
  };
  await assert.rejects(runDuo('duo_sprint', { goal: 'Verify edits' }, { cwd, run }), /최종 교차 리뷰[\s\S]*CHANGES_REQUESTED[\s\S]*부분 변경/);
  assert.equal(count, 5);
});
