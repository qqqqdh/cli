import {wrapWords,compactPath} from './guide.js';
import { execFile } from 'node:child_process';
import path from 'node:path';
import { promisify, stripVTControlCharacters } from 'node:util';
import { executable } from './providers.js';
import { bold, cyan, gray, green, red, yellow, padEnd, fitWidth, strWidth } from './ui.js';

const exec = promisify(execFile);
const plain = text => stripVTControlCharacters(String(text)).replace(/[\x00-\x1f\x7f-\x9f]/g, ' ');
const run = async (cmd,args,cwd) => (await exec(cmd,args,{
  cwd, windowsHide:true, timeout:3500, maxBuffer:1024*1024
})).stdout.trimEnd();

export async function workspace(cwd) {
  try {
    const out = await run('git',['--no-optional-locks','status','-b','--porcelain=v1','-uno'],cwd);
    const [head,...files] = out.split(/\r?\n/);
    const branch = head.slice(3).replace(/^(No commits yet on |Initial commit on )/,'').split('...')[0];
    return {branch:plain(branch), changed:files.length};
  } catch { return null; }
}

export function clearViewport(out=process.stdout) {
  if(out.isTTY && (out.ollacodeScreen || process.env.TERM!=='dumb')) out.write('\x1b[2J\x1b[H');
}

// Keep the status outside the terminal's scrolling region, including during streaming.
export const MODE_LABEL = {
  ask: gray('⏸ 매번 확인'),
  acceptEdits: green('⏵⏵ 편집 자동 승인'),
  auto: red('⏵⏵⏵ 모두 자동 (yolo)'),
};

export function pinStatus(out, config, cwd, {version,git}={}) {
  let mode='일반', previous='', size='';
  function refresh(next=mode) {
    mode=next;
    const width=(out.columns||80)-1, height=out.rows||24;
    const geometry=width+'x'+height;
    if(height<10 || width<23) {
      if(out.statusRows) out.write('\x1b7\x1b[r\x1b[H\x1b[2K\x1b[2;1H\x1b[2K\x1b[3;1H\x1b[2K\x1b8');
      out.statusRows=0;
      previous=size='';
      return;
    }
    const permission=config.restricted?'제한 모드':MODE_LABEL[config.permissionMode]??MODE_LABEL.ask;
    const project=plain(path.basename(cwd)||cwd);
    const label=cyan(' Ollacode');
    const suffix=' · '+mode+'  '+project+'  · '+permission;
    const release=version ? gray(' v'+plain(version)) : '';
    let title=label+suffix;
    if(strWidth(title+release)<=width)title=label+release+suffix;
    if(strWidth(title)>width){
      const prefix=label+' · '+mode+'  ';
      const space=width-strWidth(prefix+' · '+permission);
      title=space>=4 ? prefix+compactPath(project,space)+' · '+permission : label+' · '+permission;
    }
    if(git?.branch){
      const branch=gray('  ·  '+plain(git.branch));
      if(strWidth(title+branch)<=width)title+=branch;
    }
    const rows=[title,...modelBar(config,width)];
    if(rows.length===2)rows.push(gray('─'.repeat(width)));
    const header=rows.map((s,i)=>'\x1b['+(i+1)+';1H\x1b[2K'+fitWidth(s,width)+'\x1b[0m').join('');
    if(previous===header && size===geometry)return;
    const margins=size===geometry?'':'\x1b[4;'+height+'r';
    const first=!out.statusRows;
    out.statusRows=3;
    out.write((first?'':'\x1b7')+margins+header+(first?'\x1b[4;1H':'\x1b8'));
    previous=header;
    size=geometry;
  }
  const resize=()=>refresh();
  out.refreshStatus=refresh;
  out.on('resize',resize);
  refresh();
  return ()=>{
    out.off('resize',resize);
    delete out.refreshStatus;
    if(out.statusRows)out.write('\x1b[r');
    delete out.statusRows;
  };
}

export function welcome({version,cwd,git,servers,skills,width=process.stdout.columns||80}) {
  const w=Math.max(1,Math.min(96,width-1));
  const branch=git ? '  '+cyan(plain(git.branch))+(git.changed?yellow('  수정 '+git.changed):'') : '';
  const title=bold(cyan('Ollacode'))+gray('  v'+plain(version));
  return [title+branch,gray('  '+plain(cwd)),gray('  '+servers+' MCP   '+skills+' 스킬   /start 시작 안내'),''].map(line=>fitWidth(line,w)).join('\n');
}

export function modelBar(config,width) {
  const provider=config.provider||'ollama';
  const local=provider==='ollama';
  const name=({ollama:'Ollama',claude:'Claude Code',codex:'Codex',antigravity:'Antigravity'})[provider];
  const model=plain(local?config.model:config.providerModels?.[provider]||'CLI 기본 모델');
  const effort=local ? (typeof config.think==='boolean'?(config.think?'on':'off'):'') : plain(config.providerEfforts?.[provider]||'기본값');
  const suffix=effort?gray('  ·  추론 ')+yellow(effort):'';
  const prefix=cyan('  ● '+name)+gray('  /  ');
  const line=prefix+bold(model)+suffix;
  if(strWidth(line)<=width) return [line];
  return [cyan('  '+name)+suffix,'  '+bold(model)].map(s=>fitWidth(s,width));
}

export async function doctor(cwd) {
  const checks = await Promise.all(['codex','claude','antigravity','git','ollama'].map(async name=>{
    try {
      const [cmd,...args] = ['git','ollama'].includes(name) ? [name] : executable(name);
      const version = await run(cmd,[...args,'--version'],cwd);
      return green('✓ ') + padEnd(name,13) + plain(version.split(/\r?\n/)[0]);
    } catch (e) {
      return yellow('! ') + padEnd(name,13) + (e.killed ? '시간 초과' : '실행 확인 실패 · '+(name==='antigravity'?'agy':name)+' --version 및 PATH 확인');
    }
  }));
  return [bold('Ollacode · 환경 진단'), '  '+padEnd('Node.js',13)+process.version, ...checks,
    gray('설치와 실행 여부만 확인합니다. 로그인 확인은 /accounts 를 사용하세요.')].flatMap(s=>wrapWords(s,(process.stdout.columns||100)-1)).join('\n');
}

export function messageFor(error, provider) {
  const message = stripVTControlCharacters(error?.message ?? String(error));
  const tip = /ECONNRESET|ENETUNREACH|EAI_AGAIN|ENOTFOUND|ETIMEDOUT|network error/i.test(message)?'네트워크 연결을 확인한 후 /retry 또는 /team 에서 실패한 작업만 선택하세요.' :
    /model.*(not found|not supported|invalid|unavailable)|unsupported.*(effort|model)/i.test(message) ? '/model 에서 사용 가능한 모델과 기본 추론 수준을 다시 선택하세요.' :
    /timed? ?out|timeout/i.test(message) ? '네트워크와 /jobs 상태를 확인한 후 /retry 또는 /team retry ID 모델을 사용하세요.' :
    /not a git repository/i.test(message) ? 'Git 저장소 안에서 실행하세요.' :
    /401|unauthori[sz]ed|sign in|not logged in|authentication required/i.test(message) ?
    ({claude:'claude auth login',codex:'codex login',antigravity:'agy login'}[provider] || 'CLI 로그인 상태를 확인하세요.') :
    /429|rate limit/i.test(message) ? '사용 한도와 재시도 시간을 확인하세요.' :
    /ECONNREFUSED|fetch failed/i.test(message) && provider==='ollama' ? 'ollama serve 및 ollama list를 확인하세요.' :
    /ENOENT|PATH|spawn /i.test(message) ? 'ollacode doctor로 설치 상태를 확인하세요.' : '';
  return wrapWords('✗ '+message+(tip?'\n  → '+tip:''),(process.stdout.columns||100)-1).join('\n');
}


export function teamBar(config,width) {
  return ['claude','codex','antigravity'].map(p=>{
    const name={claude:'Claude',codex:'Codex',antigravity:'Antigravity'}[p];
    return fitWidth((config.provider===p?cyan('  ● '):gray('  ○ '))+padEnd(name,14)+
      plain(config.providerModels?.[p]||'CLI 기본 모델')+gray('  ·  '+plain(config.providerEfforts?.[p]||'기본값')),width);
  });
}
export function statusRow(mode,items,width) {
  let line=mode?'  '+mode:'';
  for (const item of items.filter(Boolean)){
    const next=(line?line+gray('  ·  '):'  ')+item;
    if(strWidth(next)<=width)line=next;
  }
  return fitWidth(line,width);
}

export function promptFooter(width,permission,items){
  return [gray('─'.repeat(Math.max(1,width-1))),statusRow(permission,items,width)];
}
