import fs from 'node:fs';
import path from 'node:path';
import {execFile} from 'node:child_process';
import {promisify,stripVTControlCharacters as clean} from 'node:util';
import {CONFIG_DIR} from './config.js';

const exec=promisify(execFile);
const binaries={codex:'codex',claude:'claude',antigravity:'agy'};
export function isolation(){
  const mode=process.env.OLLACODE_CLI_ISOLATION??'native';
  if(!['native','docker'].includes(mode))throw Error('OLLACODE_CLI_ISOLATION=native 또는 docker');
  return mode;
}

// No automatic host credentials, no host tooling, and never fall back on failure.
export function containerCommand(provider,access='model',cwd){
  if(!Object.hasOwn(binaries,provider)||!['edit','model','read'].includes(access))throw Error('격리 대상 오류');
  const args=['docker','run','--rm','--init','-i','--pull=never','--user=1000:1000','--read-only',
    '--cap-drop=ALL','--security-opt=no-new-privileges','--pids-limit=160','--memory=2048m','--cpus=2',
    '--tmpfs=/tmp:rw,nosuid,nodev,size=256m','--env=HOME=/home/agent','--env=OLLACODE_DUO_CHILD=1',
    '--mount','type=volume,source=ollacode-'+provider+'-home,target=/home/agent','--workdir=/work'];
  const network=process.env.OLLACODE_DOCKER_NETWORK??'default';
  if(!['none','default'].includes(network))throw Error('Docker 네트워크 설정 오류');
  if(network==='none')args.push('--network=none');
  if(access==='model')args.push('--tmpfs=/work:rw,nosuid,nodev,size=64m,uid=1000,gid=1000');
  else {
    if(!cwd)throw Error('격리 작업 경로 누락');
    const root=fs.realpathSync(cwd);
    if(/[\r\n,"]/.test(root)||root===path.parse(root).root)throw Error('격리 작업 경로 오류');
    args.push('--mount','type=bind,source='+root+',target=/work'+(access==='read'?',readonly':''));
  }
  args.push('--entrypoint',binaries[provider],'ollacode-'+provider+':local');
  return args;
}
export const requirements={
  codex:['--model','--json','--sandbox','--ephemeral'],
  claude:['--model','--effort','--input-format','--output-format','--tools'],
  antigravity:['--model','--effort','--input-format','--output-format','--sandbox']
};
export function missingFlags(provider,help){
  const flags=new Set(help.match(/--[a-z][a-z-]*/g)??[]);
  return requirements[provider].filter(f=>!flags.has(f));
}
export async function compatibility(){
  const {executable}=await import('./providers.js');
  fs.mkdirSync(CONFIG_DIR,{recursive:true,mode:0o700});
  const cache=path.join(CONFIG_DIR,'compat-'+isolation()+'.json');
  let previous={};
  try{previous=JSON.parse(fs.readFileSync(cache,'utf8'));}catch{}
  const results=await Promise.all(Object.keys(requirements).map(async provider=>{
    try{
      const [bin,...prefix]=executable(provider);
      const run=async args=>{
        const r=await exec(bin,[...prefix,...args],{windowsHide:true,timeout:20000,maxBuffer:1048576,cwd:CONFIG_DIR});
        return clean(r.stdout+'\n'+r.stderr).trim();
      };
      const version=(await run(['--version'])).split(/\r?\n/)[0].slice(0,100);
      const help=await run(provider==='codex'?['exec','--help']:['--help']);
      const missing=missingFlags(provider,help);
      const prior=previous[provider];
      return {provider,version,missing,changed:!!prior&&prior!==version,ok:!missing.length};
    }catch(e){return {provider,ok:false,error:e.code||'실행 실패'};}
  }));
  fs.mkdirSync(CONFIG_DIR,{recursive:true,mode:0o700});
  for(const r of results)if(r.ok)previous[r.provider]=r.version;
  fs.writeFileSync(cache,JSON.stringify(previous),{mode:0o600});
  return results;
}
export async function setup(){
  fs.mkdirSync(CONFIG_DIR,{recursive:true,mode:0o700});
  const rows=await compatibility();
  return ['Ollacode 시작 점검 · '+isolation(),
    ...rows.map(r=>(r.ok?'✓ ':'! ')+r.provider+' · '+(r.version||r.error)+(r.changed?' · 버전 변경':'')+
      (r.missing?.length?' · 누락 '+r.missing.join(', '):'')+
      (r.ok?'':isolation()==='docker'?' · Docker와 전용 이미지 확인':' · CLI 설치와 PATH 확인')),
    '설치와 필수 옵션을 검사했습니다. 로그인과 잔여 사용량은 각 CLI에서 확인하세요.',
    'ollacode → /model → /effort · /team 새 작업 · /changes 최근 편집 · /transcript 대화',
    '로컬 모델은 ollama list · 외부 CLI는 codex login / claude auth login / agy login'].join('\n');
}

// Check the actual launcher at first use and again after a binary change.
const verified=new Map();
export async function checkLaunch(provider,command,prefix,signal){
  const target=prefix.find(p=>path.isAbsolute(p)&&p.endsWith('.js'))||command;
  const stat=path.isAbsolute(target)?fs.statSync(target,{throwIfNoEntry:false}):null;
  const key=[isolation(),target,stat?.size,stat?.mtimeMs].join('|');
  if(verified.get(provider)===key)return;
  fs.mkdirSync(CONFIG_DIR,{recursive:true,mode:0o700});
  const args=provider==='codex'?['exec','--help']:['--help'];
  const result=await exec(command,[...prefix,...args],{cwd:CONFIG_DIR,windowsHide:true,timeout:20000,signal,maxBuffer:1048576});
  const missing=missingFlags(provider,result.stdout+'\n'+result.stderr);
  if(missing.length)throw Error(provider+' 필수 옵션 누락 · '+missing.join(', ')+' · ollacode doctor --compat');
  verified.set(provider,key);
}
