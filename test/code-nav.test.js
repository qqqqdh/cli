import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { test } from 'node:test';

test('the default code-nav server finds Go definitions and callers in the selected workspace', async (t) => {
  const project = fs.mkdtempSync(path.join(os.tmpdir(), 'ollacode 코드 탐색-'));
  t.after(() => fs.promises.rm(project, {recursive: true, force: true, maxRetries: 8, retryDelay: 100}));
  process.env.HOME = process.env.USERPROFILE = project; // the core keeps tool lists there
  const home = t.mock.method(os, 'homedir', () => project);
  const { loadConfig } = await import('../src/config.js');
  const { McpManager } = await import('../src/mcp.js');
  home.mock.restore();
  fs.writeFileSync(path.join(project, 'sample.go'), 'package sample\nfunc Decode() {}\nfunc Run() { Decode() }\n');
  const manager = new McpManager();
  try {
    const cfg = loadConfig(project).mcpServers['code-nav'];
    manager.register('code-nav', cfg);
    assert.deepEqual(manager.relevantTo('Decode를 어디서 호출해?'), ['code-nav']);
    await manager.ensure('code-nav');
    const { tools } = manager.servers.get('code-nav');
    assert.deepEqual(tools.map((tool) => tool.name).sort(), ['graph_ask', 'graph_callers', 'graph_map', 'lsp']);
    assert.ok(tools.every((tool) => tool.annotations.readOnlyHint));
    assert.equal(manager.search('호출')[0].tool.name, 'graph_callers');
    const def = await manager.call('code-nav', 'graph_ask', {query: 'Decode'});
    const calls = await manager.call('code-nav', 'graph_callers', {symbol: 'Decode'});
    assert.match(def.text, /sample.go:2/);
    assert.match(calls.text, /sample.go:3  Run calls Decode/);
    fs.writeFileSync(path.join(project, 'sample.js'), 'function decode() {}\ndecode();\n');
    const js = await manager.call('code-nav', 'lsp', {operation: 'goToDefinition', filePath: 'sample.js', line: 2, character: 2});
    assert.equal(js.isError, false, js.text);
    const [location] = JSON.parse(js.text);
    assert.match(location.uri, /sample\.js$/);
    assert.equal(location.range.start.line, 0);
  } finally {
    await manager.closeAll();
  }
});

test('the core is made executable before code-nav starts, and a failure does not stop the program', async (t) => {
  const { loadConfig } = await import('../src/config.js');
  const changed = [];
  const platform = Object.getOwnPropertyDescriptor(process, 'platform');
  t.after(() => Object.defineProperty(process, 'platform', platform));
  t.mock.method(fs, 'accessSync', () => { throw Error('EACCES'); });
  const chmod = t.mock.method(fs, 'chmodSync', (file, mode) => { changed.push([path.basename(file), mode]); });
  Object.defineProperty(process, 'platform', { ...platform, value: 'linux' });
  assert.match(loadConfig(os.tmpdir(), { initializeUser: false }).mcpServers['code-nav'].command, /ollacode-core-linux-/);
  const once = [`ollacode-core-linux-${process.arch}`, 0o755];
  assert.deepEqual(changed, [once, once]); // for duo and code-nav
  chmod.mock.mockImplementation(() => { throw Error('EPERM'); });
  assert.ok(loadConfig(os.tmpdir(), { initializeUser: false }).mcpServers['code-nav'].command);
});
