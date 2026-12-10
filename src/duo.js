import fs from 'node:fs';
import path from 'node:path';
import { Server } from '@modelcontextprotocol/sdk/server/index.js';
import { StdioServerTransport } from '@modelcontextprotocol/sdk/server/stdio.js';
import { CallToolRequestSchema, ListToolsRequestSchema } from '@modelcontextprotocol/sdk/types.js';
import { providers, runCli } from './providers.js';

const roles = providers.filter((p) => p !== 'ollama');
const inputSchema = {
  type: 'object', additionalProperties: false, required: ['goal'],
  properties: {
    goal: { type: 'string', minLength: 1, maxLength: 24000, description: 'Requested project change and constraints' },
    architect: { type: 'string', enum: roles, default: 'antigravity' },
    reviewer: { type: 'string', enum: roles, default: 'codex' },
  },
};
const tools = [
  { name: 'duo_plan', description: 'Send the goal to two CLI providers for a design and a reviewed division of work with files and tests.',
    inputSchema, annotations: { readOnlyHint: false, destructiveHint: false, openWorldHint: true } },
  { name: 'duo_sprint', description: 'Run a two-provider coding sprint in the configured workspace: design, peer review, assigned edits and tests. Modifies real files.',
    inputSchema, annotations: { readOnlyHint: false, destructiveHint: true, openWorldHint: true } },
];

export async function runDuo(name, input, { cwd, signal, run = runCli, progress = async () => {} }) {
  if (!tools.some((t) => t.name === name)) throw new Error('알 수 없는 Duo 도구: ' + name);
  const { goal, architect = 'antigravity', reviewer = 'codex', ...extra } = input ?? {};
  if (Object.keys(extra).length) throw new Error('지원하지 않는 Duo 인수: ' + Object.keys(extra).join(', '));
  if (typeof goal !== 'string' || !goal.trim() || goal.length > 24000) {
    throw new Error('goal에는 1~24000자의 작업 요청을 입력하세요.');
  }
  if (!roles.includes(architect) || !roles.includes(reviewer) || architect === reviewer) {
    throw new Error('architect와 reviewer에는 서로 다른 CLI 두 개를 지정하세요: ' + roles.join(', '));
  }
  const results = [];
  async function stage(label, provider, access, instruction) {
    signal?.throwIfAborted();
    await progress(label, results.length);
    const nativeFiles = provider === 'antigravity'
      ? 'This is a headless session. Use your workspace file tools to list, inspect, edit and check file contents. Leave shell-based tests for the review report if they require interactive approval. Report any pending checks.'
      : '';
    const prompt = [instruction, nativeFiles, 'Work only on the user goal. Do not delegate to other agents or Duo. Respond in the language of the goal. If you could not complete an assigned edit or review, start the report with DUO_BLOCKED and explain what remains.',
      'Goal: ' + goal, ...results.map((r) => r.label + ' (' + r.provider + '):\n' + r.text)].join('\n\n');
    try {
      const { text } = await run(provider, { prompt, access, cwd, signal });
      if (/^DUO_BLOCKED\b/i.test(text.trim())) throw new Error(text);
      results.push({ label, provider, text });
    } catch (error) {
      const partial = results.map((r) => r.label + ' (' + r.provider + ')').join(', ');
      throw new Error(label + ' (' + provider + ') 실패: ' + error.message +
        (partial ? '\n완료된 단계: ' + partial : '') +
        (access === 'edit' ? '\n작업 폴더에 부분 변경이 있을 수 있습니다. 다시 실행하기 전에 diff를 확인하세요.' : ''));
    }
  }
  await stage('설계 및 분담', architect, 'read', 'Inspect relevant files without changing them. Design a minimal solution. Assign concrete tasks, paths and acceptance checks to ' + architect + ' and ' + reviewer + '.');
  await stage('계획 리뷰', reviewer, 'read', 'Inspect the project and critique the proposal without editing. Return the final plan, with a task and file list for each named provider and verification steps.');
  if (name === 'duo_sprint') {
    await stage('담당 구현', architect, 'edit', 'Implement only your assigned tasks from the reviewed plan. Preserve unrelated work. Run relevant checks and report changed files, checks and any blockers.');
    await stage('교차 리뷰 및 보완', reviewer, 'edit', 'Inspect the actual changes, review the first implementation, complete your assigned tasks and correct issues within scope. Run the agreed checks. Report changed files, test results and unresolved items accurately.');
  }
  return results.map((r) => '## ' + r.label + ' · ' + r.provider + '\n\n' + r.text).join('\n\n');
}

export async function serveDuo(root) {
  const cwd = fs.realpathSync(path.resolve(root));
  if (!fs.statSync(cwd).isDirectory()) throw new Error('Duo 작업 폴더를 확인하세요: ' + cwd);
  const server = new Server({ name: 'ollacode-duo', version: '1.0.0' }, { capabilities: { tools: {} } });
  const closed = new AbortController();
  const nested = process.env.OLLACODE_DUO_CHILD === '1';
  let busy = false;
  server.setRequestHandler(ListToolsRequestSchema, () => ({ tools: nested ? [] : tools }));
  server.setRequestHandler(CallToolRequestSchema, async ({ params }, ctx) => {
    if (busy || nested) return { isError: true, content: [{ type: 'text', text: nested ? 'Duo 중첩 실행은 지원하지 않습니다.' : '이 서버에서 Duo 작업을 진행 중입니다.' }] };
    busy = true;
    try {
      const signal = AbortSignal.any([closed.signal, ctx.signal, AbortSignal.timeout(9 * 60_000)]);
      const token = params._meta?.progressToken;
      const progress = async (message, progress) => {
        if (token !== undefined) await ctx.sendNotification({ method: 'notifications/progress', params: { progressToken: token, progress, total: params.name === 'duo_plan' ? 2 : 4, message } });
      };
      const text = await runDuo(params.name, params.arguments, { cwd, signal, progress });
      return { content: [{ type: 'text', text }] };
    } catch (err) {
      return { isError: true, content: [{ type: 'text', text: err.message }] };
    } finally { busy = false; }
  });
  server.onclose = () => closed.abort();
  process.stdin.once('end', () => closed.abort());
  await server.connect(new StdioServerTransport());
}
