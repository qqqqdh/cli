// The duo-mcp server of 2.0.22 from src/duo.js, unchanged except for the import paths and
// the last line. The product now runs the Go server, so duo_test.go compares with this copy.
// usage: node duo-mcp-2.0.22.mjs <folder>
import fs from 'node:fs';
import path from 'node:path';
import { Server } from '@modelcontextprotocol/sdk/server/index.js';
import { StdioServerTransport } from '@modelcontextprotocol/sdk/server/stdio.js';
import { CallToolRequestSchema, ListToolsRequestSchema } from '@modelcontextprotocol/sdk/types.js';
import { budget, track } from '../../../src/usage.js';
import { runDuo } from '../../../src/duo.js';
import { duoVersion, rolePattern } from '../../../src/duoRoles.js';
import { duoStageTimeout, loadConfig } from '../../../src/config.js';

const roleSchema = { type: 'string', pattern: rolePattern, maxLength: 200,
  description: 'codex, claude, antigravity, provider/model, or ollama/model:tag' };
const inputSchema = {
  type: 'object', additionalProperties: false, required: ['goal'],
  properties: {
    goal: { type: 'string', minLength: 1, maxLength: 24000, description: 'Requested project change and constraints' },
    architect: { ...roleSchema, default: 'antigravity' },
    reviewer: { ...roleSchema, default: 'codex' },
  },
};
const tools = [
  { name: 'duo_plan', description: 'Two participants (Ollama or cloud CLI) design and review a division of work with files and checks.',
    inputSchema, annotations: { readOnlyHint: false, destructiveHint: false, openWorldHint: true } },
  { name: 'duo_sprint', description: 'Run a two-provider coding sprint in the configured workspace: design, peer review, assigned edits and tests. Modifies real files.',
    inputSchema, annotations: { readOnlyHint: false, destructiveHint: true, openWorldHint: true } },
];

export async function serveDuo(root) {
  const cwd = fs.realpathSync(path.resolve(root));
  if (!fs.statSync(cwd).isDirectory()) throw new Error('Duo 작업 폴더를 확인하세요: ' + cwd);
  const server = new Server({ name: 'ollacode-duo', version: duoVersion }, { capabilities: { tools: {} } });
  const closed = new AbortController();
  const nested = process.env.OLLACODE_DUO_CHILD === '1';
  let busy = false;
  server.setRequestHandler(ListToolsRequestSchema, () => ({ tools: nested ? [] : tools }));
  server.setRequestHandler(CallToolRequestSchema, async ({ params }, ctx) => {
    if (busy || nested) return { isError: true, content: [{ type: 'text', text: nested ? 'Duo 중첩 실행은 지원하지 않습니다.' : '이 서버에서 Duo 작업을 진행 중입니다.' }] };
    busy = true;
    try {
      const config = loadConfig(cwd, { initializeUser: false });
      const deadline = 5 * duoStageTimeout(config.duoStageTimeoutMs) + 60_000;
      const signal = AbortSignal.any([closed.signal, ctx.signal, AbortSignal.timeout(deadline)]);
      const token = params._meta?.progressToken;
      const progress = async (message, progress) => {
        if (token !== undefined) await ctx.sendNotification({ method: 'notifications/progress', params: { progressToken: token, progress, ...(params.name === 'duo_plan' ? { total: 2 } : {}), message } });
      };
      budget(config.taskTokenBudget??0);
      const text = await track(cwd,'mcp '+params.name,()=>runDuo(params.name, params.arguments, { cwd, signal, config, progress }));
      return { content: [{ type: 'text', text }] };
    } catch (err) {
      return { isError: true, content: [{ type: 'text', text: err.message }] };
    } finally { busy = false; }
  });
  server.onclose = () => closed.abort();
  process.stdin.once('end', () => closed.abort());
  await server.connect(new StdioServerTransport());
}

await serveDuo(process.argv[2]);
