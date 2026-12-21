import { execFile } from 'node:child_process';
import path from 'node:path';
import { promisify, stripVTControlCharacters } from 'node:util';
import { executable } from './providers.js';
import { bold, cyan, gray, green, yellow, fitWidth, padEnd, strWidth } from './ui.js';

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

export function welcome({ version, cwd, model, git, servers, skills, vision, width = process.stdout.columns || 80 }) {
  const w = Math.min(88, Math.max(16,width-1));
  const inside = w-4;
  const row = s => cyan('│ ') + padEnd(fitWidth(s,inside),inside) + cyan(' │');
  const edge = (left,right) => cyan(left + '─'.repeat(w-2) + right);
  const title = bold('Ollacode') + gray('  v'+version);
  const project = plain(path.basename(cwd) || cwd);
  const branch = git ? cyan('  ⎇ '+git.branch) + (git.changed ? yellow('  수정 '+git.changed) : '') : '';
  const info = [servers+' MCP', skills+' 스킬', vision && '이미지 '+plain(vision)].filter(Boolean).join(' · ');
  let location = plain(cwd);
  if (strWidth(location)>inside) {
    let suffix='';
    for (const ch of Array.from(location).reverse()) {
      if (strWidth(ch+suffix)>=inside) break;
      suffix=ch+suffix;
    }
    location='…'+suffix;
  }
  return [edge('╭','╮'),row(title+'   '+cyan(plain(model))),row(bold(project)+branch),
    row(gray(location)),
    ...(w>=43 ? [row(gray(info))] : []),edge('╰','╯'),
    fitWidth('  '+cyan('/plan')+' 설계   '+cyan('/edit')+' 편집   '+cyan('/diff')+' 비교   '+cyan('/resume')+' 이어하기',w),
    fitWidth('  '+cyan('/auto')+' 모델 선택   '+cyan('/team')+' 병렬 구현   '+cyan('/jobs')+' 진행 확인',w)
  ].join('\n');
}

export async function doctor(cwd) {
  const checks = await Promise.all(['codex','claude','antigravity','git','ollama'].map(async name=>{
    try {
      const [cmd,...args] = ['git','ollama'].includes(name) ? [name] : executable(name);
      const version = await run(cmd,[...args,'--version'],cwd);
      return green('✓ ') + name.padEnd(13) + plain(version.split(/\r?\n/)[0]);
    } catch (e) {
      return yellow('! ') + name.padEnd(13) + (e.killed ? '시간 초과' : '실행 확인 실패 · '+(name==='antigravity'?'agy':name)+' --version 및 PATH 확인');
    }
  }));
  return [bold('Ollacode · 환경 진단'), '  Node.js      '+process.version, ...checks,
    gray('설치와 실행 여부만 확인합니다. 로그인과 잔여 한도는 검사하지 않습니다.')].join('\n');
}

export function messageFor(error, provider) {
  const message = stripVTControlCharacters(error?.message ?? String(error));
  const tip = /not a git repository/i.test(message) ? 'Git 저장소 안에서 실행하세요.' :
    /401|unauthori[sz]ed|sign in|not logged in|authentication required/i.test(message) ?
    ({claude:'claude auth login',codex:'codex login',antigravity:'agy login'}[provider] || 'CLI 로그인 상태를 확인하세요.') :
    /429|rate limit/i.test(message) ? '사용 한도와 재시도 시간을 확인하세요.' :
    /ECONNREFUSED|fetch failed/i.test(message) && provider==='ollama' ? 'ollama serve 및 ollama list를 확인하세요.' :
    /ENOENT|PATH|spawn /i.test(message) ? 'ollacode doctor로 설치 상태를 확인하세요.' : '';
  return '✗ '+message+(tip?'\n  → '+tip:'');
}
