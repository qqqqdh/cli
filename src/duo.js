import {budget,track} from './usage.js';
import fs from 'node:fs';
import path from 'node:path';
import { Server } from '@modelcontextprotocol/sdk/server/index.js';
import { StdioServerTransport } from '@modelcontextprotocol/sdk/server/stdio.js';
import { CallToolRequestSchema, ListToolsRequestSchema } from '@modelcontextprotocol/sdk/types.js';
import { runCli } from './providers.js';
import { runLocalStage } from './duoLocal.js';
import { assignedFiles, duoVersion, ownsPath, parseRole, rolePattern } from './duoRoles.js';
import { duoStageTimeout, loadConfig } from './config.js';
import { workspaceSnapshot, changedFiles } from './duoWorkspace.js';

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

function runParticipant(provider, options) {
  return provider === 'ollama' ? runLocalStage(options) : runCli(provider, options);
}

export async function runDuo(name, input, { cwd, signal, config, run = runParticipant, progress = async () => {} }) {
  if (process.env.OLLACODE_DUO_CHILD==='1') throw Error('Duo 중첩 실행은 지원하지 않습니다.');
  if (!tools.some((t) => t.name === name)) throw new Error('알 수 없는 Duo 도구: ' + name);
  const { goal, architect = 'antigravity', reviewer = 'codex', ...extra } = input ?? {};
  if (Object.keys(extra).length) throw new Error('지원하지 않는 Duo 인수: ' + Object.keys(extra).join(', '));
  if (typeof goal !== 'string' || !goal.trim() || goal.length > 24000) {
    throw new Error('goal에는 1~24000자의 작업 요청을 입력하세요.');
  }
  const workers = { architect: parseRole(architect), reviewer: parseRole(reviewer) };
  if (architect === reviewer && workers.architect.provider !== 'ollama') {
    throw new Error('클라우드 역할에는 서로 다른 제공자 또는 모델을 지정하세요.');
  }
  const results = [];
  const needsAssignments = name === 'duo_sprint' && Object.values(workers).some(w => w.provider === 'ollama');
  let assignments;
  function changesBy(role, before, after) {
    const files = changedFiles(before, after);
    const unexpected = assignments && files.filter(p => !ownsPath(assignments[role], p));
    if (unexpected?.length) throw new Error(role + ' 담당 범위 밖의 변경이 있습니다. 작업 폴더의 diff를 확인하세요: ' + unexpected.join(', '));
    return files;
  }
  async function stage(label, role, access, instruction, review = false, observed = [], allowSatisfied = !observed.length) {
    signal?.throwIfAborted();
    await progress(label, results.length);
    const { provider, model } = workers[role];
    const selector = role === 'architect' ? architect : reviewer;
    const nativeFiles = provider === 'antigravity'
      ? 'This is a headless session. Use native file tools such as view_file and write_to_file for all file work, including verification. Only run shell commands when the task requires them and permission is available. Otherwise hand shell checks to the partner in the report. Report any pending checks.'
      : '';
    const ending = review
      ? 'End with VERDICT: APPROVED, VERDICT: CHANGES_REQUESTED or VERDICT: UNVERIFIED. If the goal was already satisfied without changes, provide a line CHECK: <actual observation or test and its result> then VERDICT: ALREADY_SATISFIED.'
      : 'End with DUO_STATUS: OK if the stage succeeded, or DUO_STATUS: BLOCKED if unable to complete the stage.';
    const prompt = ['Goal: ' + goal, ...results.map((r) => r.label + ' (' + r.provider + '):\n' + r.text),
      'Your role is ' + role + ' (' + selector + '). Current stage: ' + label + '.', instruction, nativeFiles,
      provider === 'ollama' ? '' : ending, 'Work only on the user goal. Do not delegate to other agents or Duo. Respond in the language of the goal.'].filter(Boolean).join('\n\n');
    try {
      const timeoutMs = duoStageTimeout(config?.duoStageTimeoutMs);
      const timeout = AbortSignal.timeout(timeoutMs);
      const stageSignal = signal ? AbortSignal.any([signal, timeout]) : timeout;
      const options = { prompt, access, cwd, signal: stageSignal, model, review, observed, allowSatisfied, config, timeoutMs, role,
        collectAssignments: provider === 'ollama' && results.length < 2, allowedFiles: assignments?.[role] };
      const { text } = await run(provider, options);
      stageSignal.throwIfAborted();
      const lines = text.trim().split(/\r?\n/).map(line => line.replace(/^[\s>#-]+/, '').replace(/[\x60*]/g, '').trim()).filter(Boolean);
      const last = lines.at(-1);
      if (lines.some(line => /^DUO_BLOCKED\b|^DUO_STATUS:\s*BLOCKED\b/i.test(line))) throw new Error(text);
      const ok = review ? /^VERDICT:\s*(APPROVED|ALREADY_SATISFIED)$/i : /^DUO_STATUS:\s*OK$/i;
      if (!ok.test(last)) throw new Error('완료 판정을 확인할 수 없습니다.\n' + text);
      const unchanged = /ALREADY_SATISFIED$/i.test(last);
      if (unchanged && !lines.some(line => /^CHECK:\s*\S/i.test(line))) throw new Error('기존 상태를 확인한 검증 결과가 없습니다.');
      results.push({ label, provider: selector, access, text });
      return unchanged;
    } catch (error) {
      signal?.throwIfAborted();
      const partial = results.map((r) => r.label + ' (' + r.provider + ')').join(', ');
      throw new Error(label + ' (' + selector + ') 실패: ' + error.message +
        (partial ? '\n완료된 단계: ' + partial : '') +
        (access === 'edit' || results.some(r => r.access === 'edit') ? '\n작업 폴더에 부분 변경이 있을 수 있습니다. 다시 실행하기 전에 diff를 확인하세요.' : ''));
    }
  }
  await stage('설계 및 분담', 'architect', 'read', 'Inspect relevant files without changing them. Design a minimal solution. Assign concrete tasks, paths and acceptance checks to the architect (' + architect + ') and reviewer (' + reviewer + ').');
  const assignmentFormat = needsAssignments && workers.reviewer.provider !== 'ollama' ? '\nBefore the last status line output exactly one line DUO_FILES: {"architect":["relative/file"],"reviewer":["other/file"]} with the actual assigned paths. Use forward slashes; a trailing slash assigns a directory. An empty list means review only. Respect the user\'s division of work.' : '';
  await stage('계획 리뷰', 'reviewer', 'read', 'Inspect the project and critique the proposal without editing. Return the final plan, with a task and file list for each role and verification steps.' + assignmentFormat);
  if (needsAssignments) assignments = assignedFiles(results.at(-1).text);
  if (name === 'duo_sprint') {
    const before = await workspaceSnapshot(cwd, undefined, signal);
    await stage('담당 구현', 'architect', 'edit', 'Implement only your assigned tasks from the reviewed plan. Preserve unrelated work. Run relevant checks and report changed files, checks and any blockers.');
    const first = await workspaceSnapshot(cwd, before, signal);
    const authorFiles = changesBy('architect', before, first);
    const alreadySatisfied = await stage('교차 리뷰 및 보완', 'reviewer', 'edit',
      'Inspect the actual changes, review the first implementation, complete your assigned tasks and run the agreed checks. Report any blockers. Observed architect file changes: ' + JSON.stringify(authorFiles), true, authorFiles);
    const after = await workspaceSnapshot(cwd, first, signal);
    const reviewerFiles = changesBy('reviewer', first, after);
    const unchanged = changedFiles(before, after).length === 0;
    let verifiedNoChange = alreadySatisfied;
    if (reviewerFiles.length) {
      verifiedNoChange = await stage('최종 교차 리뷰', 'architect', 'read',
        'Independently inspect the final files changed by the reviewer and verify the goal. Report concrete checks and unresolved issues. Changed paths: ' + JSON.stringify(reviewerFiles), true, [...reviewerFiles, ...authorFiles], unchanged);
    }
    if (unchanged && !verifiedNoChange) {
      throw new Error('검증 불가: 작업 폴더의 변경이나 기존 상태가 요청을 충족한다는 검증 결과가 없습니다.');
    }
  }
  return results.map((r) => '## ' + r.label + ' · ' + r.provider + '\n\n' + r.text).join('\n\n');
}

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
