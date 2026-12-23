import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import fs from 'node:fs/promises';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import { Agent } from '../src/agent.js';
import { core } from '../src/core.js';
import { DEFAULT_CONFIG } from '../src/config.js';
import { McpManager } from '../src/mcp.js';

const tool = (name, args) => ({ function: { name, arguments: args } });

async function fixture(t, next, maxTurns = 30, onEvent) {
  const cwd = await fs.mkdtemp(path.join(os.tmpdir(), 'ollacode-rounds-'));
  t.after(() => fs.rm(cwd, { recursive: true, force: true }));
  const calls = { model: 0, search: 0, resolve: 0, confirm: 0 };
  const agent = new Agent({ cwd, onEvent, mcpServers: ['catalog'],
    config: { ...DEFAULT_CONFIG, maxTurns, showStats: false },
    skills: { list: () => [], suggest: () => [] },
    mcp: { directTools: () => [], relevantTo: () => [], uncatalogued: () => [], sync: async () => {},
      search: () => { calls.search++; return [{ server: 'catalog', tool: { name: 'lookup', description: 'Look up records.' } }]; },
      resolve: () => { calls.resolve++; return null; } },
    ui: { confirm: async () => { calls.confirm++; return { allow: true }; } } });
  agent.chat = async function* ({ messages }) { yield { done: true, message: next(++calls.model, messages) }; };
  return { agent, calls, cwd, run: text => agent.run(text, new AbortController().signal) };
}

test('output events keep model text separate from thinking and tool results', async t => {
  const events = [];
  const f = await fixture(t, n => n === 1
    ? { tool_calls: [tool('list_dir', { path: '.' })] }
    : { thinking: '검토', content: '완료' }, 2, e => events.push(e));
  f.agent.config.showThinking = true;
  await f.run('list files');
  assert.deepEqual(events.map(e => e.type), [
    'busy', 'response:end', 'tool:preview', 'busy', 'idle', 'tool:done',
    'busy', 'thinking', 'text', 'response:end',
  ]);
  assert.equal(events.at(-3).text, '검토');
  assert.equal(events.at(-2).text, '완료');
  assert.equal(f.agent.lastAssistantText(), '완료');
});

test('alternating empty MCP targets and directory-shaped searches stop after three bad rounds', async t => {
  const f = await fixture(t, n => ({ tool_calls: [n % 2 ? tool('mcp_call_tool', {}) : tool('mcp_search_tools', { dir: '.' })] }));
  const status = await f.run('build a website');
  assert.equal(status?.stopped, 'stalled');
  assert.deepEqual(f.calls, { model: 3, search: 0, resolve: 0, confirm: 0 });
  const results = f.agent.messages.filter(m => m.role === 'tool');
  assert.match(results[0].content, /name/);
  assert.match(results[1].content, /query[\s\S]*list_dir/);
  assert.match(f.agent.lastAssistantText(), /3/);
});

test('a malformed call never executes and the model can repair it before the limit', async t => {
  const f = await fixture(t, (n, messages) => {
    if (n === 1) return { tool_calls: [tool(undefined, {}), tool('write_file', '{"path":')] };
    if (n === 2) {
      for (const c of messages.findLast(m => m.tool_calls).tool_calls) {
        assert.equal(typeof c.function.name, 'string');
        assert.equal(typeof c.function.arguments, 'object');
      }
      return { tool_calls: [tool('list_dir', '{"path":"."}')] };
    }
    return { content: 'done' };
  });
  await f.run('list project files');
  assert.equal(f.agent.lastAssistantText(), 'done');
  assert.equal(f.calls.confirm, 0);
});

test('identical MCP discoveries between invalid calls cannot keep a request alive', async t => {
  const f = await fixture(t, n => ({ tool_calls: [n % 2 ? tool('mcp_search_tools', { query: 'lookup' }) : tool('mcp_call_tool', {})] }));
  assert.equal((await f.run('find a tool'))?.stopped, 'stalled');
  assert.equal(f.calls.model, 4);
});

test('the same missing file stalls after three rounds and offers a directory lookup', async t => {
  const f = await fixture(t, n => ({ tool_calls: [
    tool('read_file', { path: n % 2 ? 'missing.txt' : './missing.txt', offset: n }),
  ] }));
  assert.equal((await f.run('read the file'))?.stopped, 'stalled');
  assert.equal(f.calls.model, 3);
  const first = f.agent.messages.find(m => m.role === 'tool');
  assert.match(first.content, /ENOENT/);
  assert.match(first.content, /list_dir/);
});

test('different failed paths and a successful directory lookup let the model recover', async t => {
  const missing = tool('read_file', { path: 'missing.txt' });
  const rounds = [
    [missing], [missing], [tool('read_file', { path: 'other.txt' })],
    [missing, tool('list_dir', {})], [missing], [missing], [tool('read_file', { path: 'actual.txt' })],
  ];
  const f = await fixture(t, (n, messages) => rounds[n - 1]
    ? { tool_calls: rounds[n - 1] } : { content: messages.at(-1).content });
  await fs.writeFile(path.join(f.cwd, 'actual.txt'), 'found the file');
  assert.equal(await f.run('find the file'), undefined);
  assert.match(f.agent.lastAssistantText(), /found the file/);
  assert.equal(f.calls.model, 8);
});

test('MCP error status distinguishes repeated failures from identical successful text', async t => {
  const f = await fixture(t, () => ({ tool_calls: [tool('mcp_call_tool', { name: 'catalog/lookup', arguments: {} })] }), 5);
  // The core keeps tool lists in the home folder.
  process.env.HOME = process.env.USERPROFILE = f.cwd;
  core().close();
  const mcp = f.agent.mcp = new McpManager(), log = path.join(f.cwd, 'log');
  t.after(() => mcp.closeAll());
  mcp.register('catalog', { command: process.execPath, args: [fileURLToPath(new URL('./mcp-fake.mjs', import.meta.url)), log] });
  await mcp.ensure('catalog');
  await fs.writeFile(log + '.fail', '');
  assert.equal((await f.run('lookup'))?.stopped, 'stalled');
  assert.equal(f.calls.model, 3);
  await fs.rm(log + '.fail');
  assert.equal((await f.run('lookup again'))?.stopped, 'limit');
  assert.equal(f.calls.model, 8);
});

test('missing write content cannot overwrite an existing file, and an explicit empty string is valid', async t => {
  const f = await fixture(t, n => n === 1 ? { tool_calls: [tool('write_file', { path: 'notes.txt' })] } : { content: 'done' });
  await fs.writeFile(path.join(f.cwd, 'notes.txt'), 'keep');
  await f.run('edit notes');
  assert.equal(await fs.readFile(path.join(f.cwd, 'notes.txt'), 'utf8'), 'keep');
  assert.equal(f.calls.confirm, 0);
  assert.match(f.agent.messages.find(m => m.role === 'tool').content, /requires "content"/);
  f.agent.chat = async function* ({messages}) { yield {done: true, message: messages.at(-1).role === 'tool'
    ? { content: 'done' } : { tool_calls: [tool('write_file', { path: 'notes.txt', content: '' })] } }; };
  await f.run('empty notes');
  assert.equal(await fs.readFile(path.join(f.cwd, 'notes.txt'), 'utf8'), '');
  assert.equal(f.calls.confirm, 1);
});

test('a repeated nonzero shell exit stalls and the exit code reaches the model', async t => {
  const f = await fixture(t, () => ({ tool_calls: [tool('run_shell', { command: 'exit 7' })] }));
  assert.equal((await f.run('run the command'))?.stopped, 'stalled');
  assert.equal(f.calls.model, 3);
  assert.match(f.agent.messages.find(m => m.role === 'tool').content, /\[exit code 7\]/);
});

test('useful tool calls in a batch make progress, the budget is per request, and the last round can finish', async t => {
  const f = await fixture(t, n => n === 7 ? { content: 'done' } : { tool_calls: [
    tool('mcp_search_tools', { dir: '.' }), tool('list_dir', {})] }, 6);
  assert.equal((await f.run('long task'))?.stopped, 'limit');
  assert.equal(f.calls.model, 6);
  await f.run('계속');
  assert.equal(f.agent.lastAssistantText(), 'done');
  assert.equal(f.calls.model, 7);
});

test('print mode honors its round budget, returns incomplete, and does not charge the thinking retry', async t => {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), 'ollacode-print-rounds-'));
  let retries = 0, rounds = 0;
  const server = http.createServer(async (req, res) => {
    let raw = '';
    for await (const chunk of req) raw += chunk;
    if (req.url === '/api/show') return res.end(JSON.stringify({ capabilities: ['completion', 'tools'] }));
    if (req.url === '/api/tags') return res.end('{"models":[]}');
    if (JSON.parse(raw).think) {
      retries++;
      res.writeHead(400);
      return res.end('{"error":"model does not support thinking"}');
    }
    rounds++;
    res.end(JSON.stringify({ done: true, message: { role: 'assistant', tool_calls: [tool('list_dir', {})] } }) + '\n');
  });
  await new Promise(r => server.listen(0, '127.0.0.1', r));
  t.after(async () => {
    server.closeAllConnections();
    await new Promise(r => server.close(r));
    await fs.rm(root, { recursive: true, force: true });
  });
  await fs.mkdir(path.join(root, '.ollacode'));
  await fs.writeFile(path.join(root, '.ollacode', 'config.json'), JSON.stringify({
    provider: 'ollama', model: 'fixture', think: true, warmup: false, maxTurns: 1, externalSkillDirs: [],
    ollamaHost: 'http://127.0.0.1:' + server.address().port,
  }));
  const bin = fileURLToPath(new URL('../bin/ollacode.js', import.meta.url));
  await assert.rejects(promisify(execFile)(process.execPath, [bin, '--no-mcp', '--max-turns', '2', '-p', 'list'],
    { cwd: root, env: { ...process.env, HOME: root, USERPROFILE: root }, timeout: 30000 }), err => {
      assert.equal(err.code, 2);
      assert.match(err.stdout, /한도\(2라운드\)/);
      return true;
    });
  assert.deepEqual([retries, rounds], [1, 2]);
});

test('changing invalid paths cannot consume all rounds',async t=>{
 const f=await fixture(t,n=>({tool_calls:[tool('read_file',{path:'absent-'+n})]}));
 assert.equal((await f.run('locate files')).stopped,'stalled');
 assert.equal(f.calls.model,6);
 assert.ok(f.agent.messages.some(m=>m.content?.includes('Change strategy')));
});

test('restricted batch defers edits, requests one native call and respects approvals',async t=>{
 const f=await fixture(t,n=>n===1?{tool_calls:[
   tool('read_file',{path:'input',offset:'1',limit:'5'}),
   tool('write_file',{path:'answer',content:'wrong'})
 ]}:n===2?{content:'{"name":"write_file","parameters":{"path":"answer","content":"never"}}'}:
 n===3?{tool_calls:[tool('write_file',{path:'answer',content:'correct'})]}:{content:'done'});
 f.agent.config.restricted=true;
 await fs.writeFile(path.join(f.cwd,'input'),'correct');
 await f.run('copy');
 assert.equal(f.calls.confirm,1);
 assert.equal(await fs.readFile(path.join(f.cwd,'answer'),'utf8'),'correct');
 assert.ok(f.agent.messages.some(m=>m.role==='tool'&&m.tool_name==='read_file'&&m.content.includes('correct')));
 f.agent.undo();
 await assert.rejects(fs.stat(path.join(f.cwd,'answer')),{code:'ENOENT'});
});

test('repeated JSON prose cannot execute a deferred edit',async t=>{
 const f=await fixture(t,n=>n===1?{tool_calls:[
  tool('read_file',{path:'missing'}),tool('write_file',{path:'answer',content:'wrong'})
 ]}:{content:'{"name":"write_file","parameters":{"path":"answer","content":"wrong"}}'});
 f.agent.config.restricted=true;
 assert.equal((await f.run('copy')).stopped,'stalled');
 assert.equal(f.calls.confirm,0);
 assert.equal(f.calls.model,3);
});
