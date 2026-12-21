import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { test } from 'node:test';

test('the default code-nav server finds Go definitions and callers in the selected workspace', async (t) => {
  const project = fs.mkdtempSync(path.join(os.tmpdir(), 'ollacode 코드 탐색-'));
  t.after(() => fs.promises.rm(project, {recursive: true, force: true, maxRetries: 8, retryDelay: 100}));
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
    const { client, tools } = manager.servers.get('code-nav');
    assert.equal(client.getServerVersion().name, 'ollacode-code-nav');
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
