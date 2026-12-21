import { meter,reserve } from './usage.js';
import fs from 'node:fs/promises';
import path from 'node:path';
import { randomUUID } from 'node:crypto';
import { loadConfig } from './config.js';
import { ollamaFetch } from './ollama.js';
import { ownsPath } from './duoRoles.js';

const fileLimit = 32_768;
const contextLimit = 64_000;
const excluded = new Set(['.git', '.ollacode', 'node_modules']);
const string = { type: 'string' };
const draft = { type: 'object', properties: { path: string, content: string }, required: ['path', 'content'] };

async function workspacePath(root, relative) {
  if (relative === '.') return root;
  if (typeof relative !== 'string' || !relative || path.isAbsolute(relative)) throw new Error('프로젝트 상대 경로가 필요합니다.');
  const parts = relative.split(/[/\\]/);
  let full = root;
  for (const part of parts) {
    if (!part || /[. ]$|[<>:"|?*\x00-\x1f]/.test(part) || excluded.has(part.toLowerCase()) ||
        /^(con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\.|$)/i.test(part)) throw new Error('지원하지 않는 작업 경로: ' + relative);
    full = path.join(full, part);
    const stat = await fs.lstat(full).catch(e => { if (e.code !== 'ENOENT') throw e; });
    if (stat?.isSymbolicLink()) throw new Error('링크 경로는 사용할 수 없습니다: ' + relative);
  }
  return full;
}

async function readText(file, stat) {
  if (!stat.isFile() || stat.size > fileLimit) throw new Error('32 KiB 이하의 텍스트 파일이 필요합니다.');
  const data = await fs.readFile(file);
  if (data.includes(0)) throw new Error('바이너리 파일입니다.');
  return new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(data);
}

export async function runLocalStage(options) {
  if (!options.review || options.access !== 'edit') return localTurn(options);
  // A local model proposes text before it reaches disk. Give the reviewer the
  // resulting file observations in a separate read-only call before its verdict.
  const change = options.allowedFiles?.length ? await localTurn({ ...options, review: false,
    prompt: options.prompt + '\nImplementation substep: perform your assigned edits and return OK or BLOCKED. You will review the actual result after the files have been saved.' }) : { written: [], text: '' };
  const observed = [...new Set([...(options.observed ?? []), ...change.written])];
  const verdict = await localTurn({ ...options, access: 'read', observed, allowSatisfied: !observed.length,
    prompt: options.prompt + '\nReview substep: editing has ended. Independently inspect the actual final contents and return your verdict. Your implementation report:\n' + change.text });
  return { text: [change.text, verdict.text].filter(Boolean).join('\n\n') };
}

async function localTurn({ cwd, model, prompt, access, review, role, allowedFiles, collectAssignments,
  signal, observed = [], allowSatisfied = !observed.length, config = loadConfig(cwd, { initializeUser: false }) }) {
  const root = await fs.realpath(cwd);
  const seen = new Map();
  let budget = contextLimit;
  async function inspect(relative) {
    const file = await workspacePath(root, relative);
    const stat = await fs.lstat(file);
    let content;
    if (stat.isDirectory()) {
      const items = (await fs.readdir(file, { withFileTypes: true })).filter(e => !excluded.has(e.name.toLowerCase()) && !e.isSymbolicLink());
      content = items.slice(0, 200).map(e => e.name + (e.isDirectory() ? '/' : '')).join('\n') + (items.length > 200 ? '\n…' : '');
    } else {
      content = await readText(file, stat);
    }
    if (content.length > budget) throw new Error('이 단계의 파일 읽기 한도를 초과했습니다.');
    budget -= content.length;
    if (stat.isFile()) seen.set(file, content);
    return { path: relative, content };
  }
  async function inspectAll(paths) {
    const result = [];
    for (const p of paths) {
      try { result.push(await inspect(p)); }
      catch (e) { result.push({ path: p, error: e.code ?? e.message }); }
    }
    return result;
  }

  // Models without native tool calling can still inspect files and propose exact edits.
  const statuses = review ? ['APPROVED', 'CHANGES_REQUESTED', 'UNVERIFIED'] : ['OK'];
  if (review && allowSatisfied) statuses.push('ALREADY_SATISFIED');
  const properties = { status: { type: 'string', enum: ['INSPECT', 'BLOCKED', ...statuses] },
    report: string, paths: { type: 'array', items: string } };
  if (access === 'edit') {
    const exact = allowedFiles?.length && allowedFiles.every(p => !p.endsWith('/'));
    const item = exact ? { ...draft, properties: { ...draft.properties, path: { type: 'string', enum: allowedFiles } } } : draft;
    properties.writes = { type: 'array', items: item };
  }
  if (collectAssignments) {
    properties.architectFiles = { type: 'array', items: string, description: 'Relative paths the architect must create or edit.' };
    properties.reviewerFiles = { type: 'array', items: string, description: 'Relative paths the reviewer must create or edit.' };
  }
  const schema = { type: 'object', properties, required: Object.keys(properties), additionalProperties: false };
  const messages = [{ role: 'system', content: [
    'You are the named participant in a real coding sprint. Return one JSON object following the schema.',
    'INSPECT with paths reads project files or directories, then you can answer again. Only the supplied file observations are evidence.',
    access === 'edit' ? 'Implement your own assigned files NOW using writes: [{path,content}] with the complete exact UTF-8 text. Inspect existing files before replacing. An empty writes array makes no changes.' : 'Read-only phase. Do not propose writes.',
    review ? 'Decide from the workspace observations now on disk. APPROVED means the requested work passes your checks. CHANGES_REQUESTED means a specific defect remains: identify the affected file and the failed check. UNVERIFIED means you lack evidence. In report give the checks, observed values and outstanding issues. If offered, ALREADY_SATISFIED requires an actual CHECK: line and no edits.'
      : 'Return OK for a completed stage, BLOCKED if unable to complete it. Describe your contribution briefly in report.',
    'Do not claim to run shell commands or tests. Report any required check that you could not perform.',
  ].join('\n') }, { role: 'user', content: prompt }];
  const initial = [...new Set(['.', ...observed])].slice(0, 33);
  const observations = await inspectAll(initial);
  if (review && (new Set(observed).size > 32 || observations.some(o => o.error && o.error !== 'ENOENT'))) {
    throw new Error('최종 변경 파일 전체를 읽어 검증할 수 없습니다.');
  }
  messages.push({ role: 'user', content: 'Actual workspace observations:\n' + JSON.stringify(observations) +
    '\nYour active role is ' + role + '.' +
    (collectAssignments ? ' PLAN ONLY. No files have been changed. In future tense explain what each participant will do. Fill architectFiles and reviewerFiles with their separate assigned relative paths from the goal.' : '') +
    (access === 'edit' && allowedFiles ? ' Only implement the files assigned to YOU: ' + JSON.stringify(allowedFiles) + '. Leave the other role\'s work to them.' : '') });

  for (let turn = 0; turn < 8; turn++) {
    signal?.throwIfAborted();
    const release=reserve(JSON.stringify({messages,schema}));
    const res = await ollamaFetch(config.ollamaHost + '/api/chat', { method: 'POST', signal,
      headers: { 'content-type': 'application/json' }, body: JSON.stringify({ model, messages, format: schema,
        stream: false, keep_alive: config.keepAlive, options: { temperature: 0, num_ctx: config.numCtx } }) });
    if (!res.ok) throw new Error('Ollama ' + model + ' HTTP ' + res.status + ': ' + (await res.text()).slice(0, 500));
    const body = await res.json();
    meter('ollama', model, body,release);
    if (!body.done || body.done_reason === 'length') throw new Error('Ollama의 단계 응답이 끝나지 않았습니다.');
    const raw = body.message?.content;
    const answer = JSON.parse(raw);
    const writes = answer.writes ?? [];
    if (!Array.isArray(writes) || writes.length > 32 || (writes.length && access !== 'edit')) throw new Error('허용되지 않은 파일 변경입니다.');
    if (answer.status === 'INSPECT') {
      if (writes.length || !Array.isArray(answer.paths) || !answer.paths.length || answer.paths.length > 32) throw new Error('Ollama의 파일 조회 요청이 잘못되었습니다.');
      messages.push({ role: 'assistant', content: raw }, { role: 'user', content: 'Actual workspace observations:\n' + JSON.stringify(await inspectAll(answer.paths)) });
      continue;
    }
    if (!statuses.includes(answer.status) || typeof answer.report !== 'string' || !answer.report.trim()) throw new Error(answer.report || 'Ollama가 단계를 완료하지 못했습니다.');
    if (writes.length && !['OK', 'APPROVED'].includes(answer.status)) throw new Error('승인되지 않은 편집입니다.');
    if (allowedFiles && writes.some(w => typeof w?.path !== 'string' || !ownsPath(allowedFiles, w.path))) {
      throw new Error('담당 파일 범위를 벗어난 편집입니다.');
    }
    const written = [];
    for (const { path: relative, content } of writes) {
      signal?.throwIfAborted();
      if (typeof content !== 'string' || Buffer.byteLength(content) > fileLimit) throw new Error('지원하지 않는 파일 내용입니다.');
      const file = await workspacePath(root, relative);
      const stat = await fs.lstat(file).catch(e => { if (e.code !== 'ENOENT') throw e; });
      if (stat ? !seen.has(file) || seen.get(file) !== await readText(file, stat) : seen.has(file)) {
        throw new Error('기존 파일을 다시 확인해야 합니다: ' + relative);
      }
      if (stat && seen.get(file) === content) continue;
      await fs.mkdir(path.dirname(file), { recursive: true });
      if (!stat) await fs.writeFile(file, content, { flag: 'wx', signal });
      else {
        const tmp = path.join(path.dirname(file), '.duo-' + randomUUID() + '.tmp');
        try {
          await fs.writeFile(tmp, content, { flag: 'wx', mode: stat.mode, signal });
          signal?.throwIfAborted();
          await fs.rename(tmp, file);
        } finally { await fs.rm(tmp, { force: true }); }
      }
      written.push(relative);
    }
    const evidence = collectAssignments ? '\nDUO_FILES: ' + JSON.stringify({ architect: answer.architectFiles, reviewer: answer.reviewerFiles }) :
      access === 'edit' ? '\nFiles written: ' + JSON.stringify(written) : '';
    const prefix = collectAssignments ? 'Plan (read-only, no files edited):\n' : '';
    return { text: prefix + answer.report.trim() + evidence + '\n' + (review ? 'VERDICT: ' : 'DUO_STATUS: ') + answer.status,
      written };
  }
  throw new Error('Ollama가 파일 조회 횟수 내에 작업 결과를 반환하지 않았습니다.');
}
