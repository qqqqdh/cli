import {isolation,containerCommand,checkLaunch} from './runtime.js';
import {permit,mask} from './guard.js';
import { meter,reserve } from './usage.js';
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { createInterface } from 'node:readline';
import { readOnlyCodexArgs } from './readOnlyCodex.js';
import { CONFIG_DIR } from './config.js';

const binaries = { codex: 'codex', claude: 'claude', antigravity: 'agy' };
export const providers = ['ollama', ...Object.keys(binaries)];

export function checkProvider(name) {
  if (!providers.includes(name)) throw new Error('지원하는 provider: ' + providers.join(', '));
  return name;
}

// Do not pass prompts or model names through cmd.exe, even for npm installations.
export function executable(provider,access='model',cwd) {
  if(isolation()==='docker')return containerCommand(provider,access,cwd);
  const name = binaries[provider];
  if (process.platform !== 'win32') return [name];
  const directories = process.env.PATH.split(path.delimiter).filter(Boolean);
  for (const dir of directories) {
    if (!path.isAbsolute(dir)) continue;
    const exe = path.join(dir, name + '.exe');
    if (fs.existsSync(exe)) return [exe];
    const entry = { codex: '@openai/codex/bin/codex.js', claude: '@anthropic-ai/claude-code/cli.js' }[name];
    if (entry && fs.existsSync(path.join(dir, 'node_modules', entry))) {
      return [process.execPath, path.join(dir, 'node_modules', entry)];
    }
  }
  throw new Error(name + ' CLI를 설치하고 PATH 및 로그인을 확인하세요.');
}

// access: "model" uses Ollacode's own tool loop; Duo uses native workspace access.
export function invocation(provider, { model, effort, access, prompt, timeoutMs = 180_000 }) {
  const select = model ? ['--model', model] : [];
  if (effort) {
    if (!/^(none|minimal|low|medium|high|xhigh|max|ultra|persistent)$/.test(effort)) throw Error('잘못된 추론 수준');
    if (provider === 'codex') select.push('-c','model_reasoning_effort='+JSON.stringify(effort));
    else select.push('--effort',effort);
  }
  const edit = access === 'edit';
  if (provider === 'codex') {
    const tools = access === 'model' ? ['--ignore-user-config', '--disable', 'shell_tool', '--disable', 'unified_exec', '-c', 'web_search="disabled"'] : [];
    return { args: ['exec', '--ephemeral', '--skip-git-repo-check',
      '--sandbox', edit ? 'workspace-write' : 'read-only', '--json', ...tools, ...select, '-'], input: prompt };
  }
  if (provider === 'claude') {
    const tools = access === 'model' ? ['--tools', ''] : edit ? [] : ['--tools', 'Read,Grep,Glob'];
    return { args: ['-p', '--output-format', 'json', '--strict-mcp-config', '--no-session-persistence',
      '--permission-mode', edit ? 'acceptEdits' : 'dontAsk', ...tools, ...select], input: prompt };
  }
  if (provider !== 'antigravity') throw new Error('외부 CLI가 아닙니다: ' + provider);
  const args = ['--input-format', 'stream-json', '--output-format', 'stream-json', '--print-timeout', Math.ceil(timeoutMs / 1000) + 's', '--sandbox',
    '--disable-slash-commands', '--mode', edit ? 'accept-edits' : 'plan', ...select];
  if (!edit) {
    const deny = ['write_file(*)', 'command(*)', 'mcp(*)', 'read_url(*)', 'execute_url(*)'];
    if (access === 'model') deny.push('read_file(*)');
    args.push('--settings', JSON.stringify({ permissions: { deny } }));
  }
  return { args, input: JSON.stringify({ event: 'user', message: { content: prompt } }) + '\n' };
}

function collect(provider, state, line) {
  if (!line.trim()) return;
  const e = JSON.parse(line);
  if (provider === 'codex') {
    if (e.type === 'item.completed' && e.item?.type === 'agent_message') state.text = e.item.text;
    if (e.type === 'turn.completed') { state.done = true; state.usage = e.usage; }
    if (e.type === 'turn.failed') state.error = e.error?.message || 'turn.failed';
  } else if (provider === 'antigravity' && e.event === 'result') {
    state.done = e.result.status === 'SUCCESS';
    state.error = state.done ? null : (e.result.error || e.result.status);
    state.text = e.result.response;
    state.usage = e.result.usage;
  } else if (provider === 'claude' && e.type === 'result') {
    state.done = !e.is_error && e.subtype === 'success';
    state.error = state.done ? null : (e.result || e.errors?.join('\n') || e.subtype);
    state.text = e.result;
    state.usage = e.usage;
  }
}

export async function runCli(provider, { prompt, model, effort, cwd, access = 'model', signal, timeoutMs = 180_000 }) {
  if (model && typeof model==='object') ({model,effort}=model);
  permit(provider,access);
  prompt=mask(prompt);
  const [command, ...prefix] = executable(provider,access,cwd);
  await checkLaunch(provider,command,prefix,signal);
  const release=reserve(prompt);
  try{
  const { args, input } = invocation(provider, { prompt, model, effort, access, timeoutMs });
  const timeout = AbortSignal.timeout(timeoutMs);
  signal = signal ? AbortSignal.any([signal, timeout]) : timeout;
  signal.throwIfAborted();
  if (provider === 'codex' && access === 'read') {
    args.splice(1, 0, ...await readOnlyCodexArgs(command, prefix, cwd, signal));
  }
  // agy's background service can keep its working directory open on Windows.
  if (access === 'model') {
    cwd = path.join(CONFIG_DIR, 'provider-workspaces', provider);
    fs.mkdirSync(cwd, { recursive: true, mode: 0o700 });
  }
  return await new Promise((resolve, reject) => {
    const proc = spawn(command, [...prefix, ...args], {
      cwd, windowsHide: true, detached: process.platform !== 'win32', stdio: ['pipe', 'pipe', 'pipe'],
      env: { ...process.env, OLLACODE_DUO_CHILD: '1' },
    });
    const state = {};
    let diagnostic = '', failure;
    const stop = () => {
      if (!proc.pid || proc.exitCode !== null) return;
      if (process.platform === 'win32') {
        const killer = spawn(path.join(process.env.SystemRoot, 'System32', 'taskkill.exe'),
          ['/PID', String(proc.pid), '/T', '/F'], { windowsHide: true, stdio: 'ignore' });
        killer.on('error', () => proc.kill());
      } else {
        try { process.kill(-proc.pid, 'SIGKILL'); } catch { proc.kill(); }
      }
    };
    signal?.addEventListener('abort', stop, { once: true });
    const lines = createInterface({ input: proc.stdout, crlfDelay: Infinity });
    lines.on('line', (line) => {
      try {
        collect(provider, state, line);
        if (provider === 'antigravity' && (state.done || state.error)) proc.stdin.end();
      } catch { diagnostic = (diagnostic + '\n' + line).slice(-1800); }
    });
    proc.stderr.setEncoding('utf8').on('data', (s) => { diagnostic = (diagnostic + s).slice(-1800); });
    proc.stdin.on('error', (err) => { if (err.code !== 'EPIPE') failure = err; });
    proc.on('error', (err) => { failure = err; });
    proc.once('close', (code) => {
      signal?.removeEventListener('abort', stop);
      if (signal?.aborted) return reject(signal.reason);
      if (failure || code !== 0 || !state.done || !state.text?.trim()) {
        const detail = failure?.message || state.error || diagnostic.trim() || '최종 응답이 없습니다.';
        return reject(new Error(provider + ' CLI 실행 실패 (' + code + '): ' + detail));
      }
      meter(provider, model, state.usage,release);
      resolve({ text: state.text.trim(), usage: state.usage ?? {} });
    });
    if (provider === 'antigravity') proc.stdin.write(input, 'utf8');
    else proc.stdin.end(input, 'utf8');
  });
  }finally{release();}
}

// A tool request is a proposal. The Agent validates the tool name, shows the diff
// and checks permissions before it executes anything in the actual project.
export async function* cliChat(provider, options, cwd) {
  const tools = options.tools ?? [];
  const contract = tools.length
    ? 'Return exactly one JSON object. To use an Ollacode tool return {"tool":"name","arguments":{...}}. To answer return {"answer":"your Markdown response"}.'
    : 'Return only the requested answer.';
  const prompt = ['Act as the model for Ollacode. The JSON below contains the conversation in role order.',
    'Use only the supplied tools through the response contract. Do not use native tools.',
    contract, JSON.stringify({ messages: options.messages, tools })].join('\n');
  let shown='';
  const {text,usage}=options.session
    ?await options.session.request(options.messages,tools,contract,part=>{
      if(options.preview){shown+=part;options.preview(part);}
    },options.signal)
    :await runCli(provider,{prompt,model:options.model,effort:options.effort,cwd,signal:options.signal});
  let message = { content: text };
  if (tools.length) {
    const unwrapped = text.replace(/^\x60{3}(?:json)?\s*\n([\s\S]*?)\n\x60{3}$/i, '$1');
    let reply;
    try { reply = JSON.parse(unwrapped); } catch {}
    if (typeof reply?.tool === 'string' && reply.arguments && typeof reply.arguments === 'object' && !Array.isArray(reply.arguments)) {
      message = { content: '', tool_calls: [{ function: { name: reply.tool, arguments: reply.arguments } }] };
    } else if (typeof reply?.answer === 'string') message.content = reply.answer;
    else if (reply?.tool) throw new Error(provider + ' CLI의 도구 호출 인수가 잘못되었습니다.');
  }
  const inputTokens = (usage.input_tokens ?? 0) + (usage.cache_read_input_tokens ?? 0) + (usage.cache_creation_input_tokens ?? 0);
  if(shown&&message.content?.startsWith(shown))message.content=message.content.slice(shown.length);
  yield { message, done: true, prompt_eval_count: inputTokens, eval_count: usage.output_tokens ?? 0 };
}
