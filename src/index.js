import {service,serve} from './service.js';
import {sandbox} from './sandbox.js';
import {queue,work} from './queue.js';
import {collaboration} from './collaboration.js';
import { checkpoint } from './checkpoints.js';
import { trust, trusted } from './trust.js';
import { clearViewport, pinStatus, welcome, workspace, doctor, messageFor } from './terminal.js';
import { track, usage, budget } from './usage.js';
import { gitDiff, trio } from './workflow.js';
import fs from 'node:fs';
import path from 'node:path';
import { parseArgs } from 'node:util';
import { loadConfig, workerModels, USER_CONFIG, projectConfigPath } from './config.js';
import { McpManager } from './mcp.js';
import { Agent } from './agent.js';
import { SkillRegistry } from './skills.js';
import { startRepl } from './repl.js';
import { runMcpCommand, MCP_HELP } from './mcpCommands.js';
import { findVisionModel } from './images.js';
import { checkProvider } from './providers.js';
import { cyan, dim, gray, green, red, yellow, println, oneLine } from './ui.js';

import {USAGE,VERSION,installedVersion} from './help.js';
export async function main(argv) {
  if(argv.length===1&&argv[0]==='study')return (await import('./evaluate.js')).study();
  const cwd = process.cwd();
  if(argv[0]==='setup'||(argv[0]==='doctor'&&argv[1]==='--compat')){
    const {setup}=await import('./runtime.js');
    const text=await setup();
    if(text.includes('\n! '))process.exitCode=1;
    return println(text);
  }
  if(argv[0]==='service-login'){
    const {projectKey}=await import('./trust.js');
    if(!path.isAbsolute(argv[1])||projectKey(argv[1])!==argv[2])throw Error('시작 경로 변경 감지');
    return println(await service(argv[1],'start'));
  }
  if(argv[0]==='isolate'){
    const {isolated}=await import('./isolate.js');
    const result=await isolated(cwd,argv[1]||'',new AbortController().signal);
    if(!result.ok)process.exitCode=1;
    return println((result.ok?'PASS':'FAIL')+' · '+result.log);
  }
  if(argv[0]==='mail'){
    const {post}=await import('./mailbox.js');
    return println(post(cwd,argv[1],argv[2],argv.slice(3).join(' ')));
  }
  if(argv[0]==='project-check'){
    const {inspectProject}=await import('./scale.js');
    const result=inspectProject(cwd);
    if(result.truncated)process.exitCode=2;
    return println(JSON.stringify(result));
  }
  if (argv[0]==='collab') return println(collaboration);
  if (argv[0] === 'duo-mcp') {
    const { values } = parseArgs({ args: argv.slice(1), options: { root: { type: 'string' } } });
    const { serve } = await import('./core.js');
    process.exitCode = await serve('duo-mcp', '--root', path.resolve(values.root ?? cwd));
    return;
  }
  if (argv.length===1 && argv[0]==='doctor') return println(await doctor(cwd));
  if (argv[0] === 'checkpoint') return println(checkpoint(cwd,argv.slice(1).join(' ')||'list'));
  if (argv[0] === 'trust') return println(trust(cwd,argv[1]));
  if (argv[0] === 'usage') return println(usage(cwd, argv[1]));
  if (argv[0] === 'diff') return println(await gitDiff(cwd, argv.slice(1).join(' ')));
  if(argv.length===1 && ['--version','-v'].includes(argv[0])) return println(installedVersion());
  if(argv.length===1 && ['--help','-h'].includes(argv[0])) return println(USAGE);
  const config = loadConfig(cwd);
  budget(config.taskTokenBudget??0);
  if(argv[0]==='sandbox')return println(await track(cwd,'sandbox',()=>sandbox(cwd,argv.slice(1))));
  if(argv[0]==='service-worker')return serve(cwd,workerModels(config));
  if(argv[0]==='service')return println(await service(cwd,argv.slice(1).join(' ')||'status'));
  if(argv[0]==='queue-worker')return work(cwd,argv[1]);
  if(argv[0]==='queue')return println(await queue(cwd,argv.slice(1).join(' ')||'list',{models:workerModels(config)}));
  if (argv[0] === 'trio') {
    const ac = new AbortController();
    const cancel = () => ac.abort();
    process.once('SIGINT', cancel);
    try { await track(cwd, 'trio plan', () => trio(cwd, argv.slice(1).join(' '), ac.signal, println, workerModels(config))); }
    finally { process.off('SIGINT', cancel); }
    return;
  }

  if (argv[0] === 'mcp') {
    if (argv[1] === 'help' || argv[1] === '--help') return println(MCP_HELP);
    return runMcpCommand(argv.slice(1), { cwd, config });
  }
  if (argv[0] === 'skills') {
    const skills = new SkillRegistry({ cwd, externalDirs: config.externalSkillDirs });
    const list = argv[1] ? skills.search(argv.slice(1).join(' '), 30) : skills.list();
    for (const s of list) println(`  ${cyan(s.name)} ${gray(`[${s.source}]`)} ${gray(oneLine(s.description, 90))}`);
    return println(gray(`\n  총 ${list.length}개`));
  }

  const { values, positionals } = parseArgs({
    args: argv,
    options: {
      provider: { type: 'string' },
      model: { type: 'string', short: 'm' },
      print: { type: 'string', short: 'p' },
      image: { type: 'string', short: 'i', multiple: true },
      continue: { type: 'boolean', short: 'c' },
      resume: { type: 'boolean', short: 'r' },
      'one-shot': {type:'boolean'},
      restricted: {type:'boolean'},
      ponytail: { type: 'string' },
      fast: { type: 'boolean', short: 'f' },
      yolo: { type: 'boolean' },
      'no-mcp': { type: 'boolean' },
      'max-turns': { type: 'string' },
      budget: { type:'string' },
      ctx: { type: 'string' },
      version: { type: 'boolean', short: 'v' },
      help: { type: 'boolean', short: 'h' },
    },
    allowPositionals: true,
  });
  if (values.help) return println(USAGE);
  if (values.version) return println(installedVersion());

  if(values['one-shot'])config.persistent=false;
  if(config.restricted)values.restricted=true;
  if(values.restricted){config.restricted=true;values['no-mcp']=true;config.permissionMode='ask';}
  config.provider = checkProvider(values.provider ?? config.provider);
  config.maxTurns = Number(values['max-turns'] ?? config.maxTurns);
  if (!Number.isSafeInteger(config.maxTurns) || config.maxTurns < 1) throw new Error('maxTurns 또는 --max-turns에는 양의 정수를 입력하세요.');
  if (values.model) {
    if (config.provider === 'ollama') config.model = values.model;
    else {
      if (values.model!==config.providerModels[config.provider]) delete config.providerEfforts[config.provider];
      config.providerModels[config.provider] = values.model;
    }
  }
  if(values.budget!==undefined) budget(values.budget);
  if (values.yolo&&!values.restricted) config.permissionMode = 'auto';
  if (values.ctx !== undefined) {
    config.numCtx = Number(values.ctx);
    if (!Number.isSafeInteger(config.numCtx) || config.numCtx < 1) throw Error('--ctx에는 양의 정수가 필요합니다.');
  }
  if (values.ponytail) config.ponytail = values.ponytail;
  if (values.fast) config.fast = true;
  if (!['ask', 'acceptEdits', 'auto'].includes(config.permissionMode)) config.permissionMode = 'ask';
  const images = (values.image ?? []).map((p) => path.resolve(cwd, p));

  let prompt = values.print;
  if (prompt === undefined && !process.stdin.isTTY) {
    prompt = await new Promise((r) => { let s = ''; process.stdin.on('data', (d) => (s += d)).on('end', () => r(s)); });
  }
  const interactive = prompt === undefined;
  // Piped and print calls are single requests. Preserve the stateless CLI protocol.
  if(!interactive)config.persistent=false;

  if(values.restricted)config.mcpServers={};
  const servers = values['no-mcp'] ? {} : config.mcpServers;
  const names = Object.entries(servers).filter(([, d]) => !d.disabled).map(([n]) => n);
  const mcp = new McpManager(config);
  const skills = new SkillRegistry({ cwd, externalDirs: config.externalSkillDirs });
  const agent = new Agent({ config, mcp, skills, cwd, mcpServers: names });
  await agent.setModel(agent.selectedModel);
  const vision = agent.local ? await findVisionModel(config) : null;
  agent.visionAvailable = !!vision;
  const statusLine = (name, s) => s.status === 'connected'
    ? `  ${green('●')} ${name} ${gray(`${s.tools.length} tools · ${mcp.modeOf(name)} 모드`)}`
    : s.status === 'disabled' ? null
      : `  ${red('●')} ${name} ${red('연결 실패')} ${dim(oneLine(s.error, 100))} ${gray('(/mcp 로 확인)')}`;
  if (!interactive) {
    await mcp.registerAll(servers, (name, s) => { if (s.status === 'failed') println(statusLine(name, s)); });
    const ac = new AbortController();
    process.on('SIGINT', () => ac.abort());
    try {
      const result = await track(cwd, 'print', () => agent.run(prompt.trim(), ac.signal, { images }));
      process.exitCode = result?.stopped ? 2 : 0;
    } catch (e) {
      console.error(messageFor(e, config.provider));
      process.exitCode = 1;
    } finally {
      agent.disconnect();
      await mcp.closeAll();
    }
    return;
  }

  // ---------- interactive ----------
  if(config.think===undefined&&/^deepseek-r1(?:$|:)/i.test(config.model))config.think=false;
  const out = process.stdout;
  const dedicated = out.isTTY && (process.platform==='win32' || process.env.TERM !== 'dumb') && process.env.OLLACODE_INLINE !== '1';
  let unpin;
  function restoreScreen() {
    if (!out.ollacodeScreen) return;
    unpin?.();
    out.ollacodeScreen = false;
    out.write('\x1b[?1049l');
  }
  if (dedicated) {
    out.ollacodeScreen = true;
    process.once('exit', restoreScreen);
    out.write('\x1b[?1049h');
  }
  try {
    clearViewport();
    if (dedicated) unpin=pinStatus(out,config,cwd,{version:VERSION,git:await workspace(cwd)});
    await runInteractive();
  } finally {
    process.off('exit', restoreScreen);
    if (dedicated) restoreScreen();
  }
  process.exit(0);

  async function runInteractive() {
    if (path.relative(USER_CONFIG,projectConfigPath(cwd)) && !trusted(cwd) && fs.existsSync(projectConfigPath(cwd)))
      println(yellow('프로젝트 설정 무시 중 · 파일을 검토한 후 ollacode trust allow 로 허용하세요.'));
    if (!dedicated) println(welcome({version:VERSION, cwd, git:await workspace(cwd),
      servers:names.length, skills:skills.list().length}));
    if (agent.capabilities && !agent.supportsTools()) println(yellow('  이 모델은 도구 호출을 지원하지 않습니다. /model 로 변경하세요.'));
    if (!dedicated) println();
    await startRepl({
      agent, mcp, skills, config, cwd,
      resume: values.continue ? 'last' : values.resume ? 'pick' : null,
      initial: positionals.join(' ').trim() || null,
      initialImages: images,
      connecting: (notify) => mcp.registerAll(servers, (name, s) => {
        const line = statusLine(name, s);
        if (line) notify(line);
      }),
    });
    await mcp.closeAll();
  }
}
