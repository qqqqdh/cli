import fs from 'node:fs';
import path from 'node:path';
import {USER_CONFIG} from './config.js';

export function policy(provider){
  let cfg;
  try{cfg=JSON.parse(fs.readFileSync(USER_CONFIG,'utf8').replace(/^\uFEFF/,''));}
  catch(e){if(e.code==='ENOENT')return {};throw Error('사용자 권한 설정을 읽을 수 없습니다. '+USER_CONFIG);}
  const p=cfg.policies?.[provider]??{};
  for(const key of ['model','read','edit','shell','mcp','write']){
    if(key in p&&typeof p[key]!=='boolean')throw Error('권한 설정 오류 · '+key);
  }
  return p;
}
export function permit(provider,key){
  if(policy(provider)[key]===false)throw Error('사용자 정책으로 차단 · '+provider+' / '+key);
}
export function mask(text){
  return text.replace(/-----BEGIN ([A-Z0-9 ]*PRIVATE KEY)-----[\s\S]*?(?:-----END \1-----|$)/gi,'[PRIVATE KEY REMOVED]')
    .replace(/\b(?:eyJ[\w-]+\.[\w-]+\.[\w-]+|xox[baprs]-[\w-]+)\b/g,'[REDACTED]')
    .replace(/(\b[\w+.-]+:\/\/)[^/\s@]+@/gi,'$1[REDACTED]@')
    .replace(/\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[A-Z0-9]{16})\b/g,'[REDACTED]')
    .replace(/(\bBearer\s+)[a-z0-9._~+/=-]{8,}/gi,'$1[REDACTED]')
    .replace(/(\b(?:[\w-]*api[_-]?key|password|[\w-]*token|client_secret)["']?\s*[:=]\s*["']?)[^"'\s,;}{]{6,}/gi,'$1[REDACTED]');
}

export function restrictTool(root,name,args){
  if(['run_shell','glob','grep'].includes(name)||name.startsWith('mcp_'))throw Error('제한 모드에서 셸·검색·MCP를 사용할 수 없습니다.');
  if(!['read_file','list_dir','edit_file','write_file'].includes(name))throw Error('제한 모드에서 허용되지 않은 도구');
  if(args.path!=null&&typeof args.path!=='string')throw Error('경로 오류');
  const base=fs.realpathSync(root);
  const rel=path.relative(base,path.resolve(base,args.path||'.'));
  if(path.isAbsolute(rel)||rel.split(path.sep).some(k=>k.startsWith('.')||/[:]|[ .]$|\.(pem|key|pfx|p12)$/i.test(k)))throw Error('제한 경로');
  let at=base;
  for(const part of rel.split(path.sep)){
    at=path.join(at,part);
    const s=fs.lstatSync(at,{throwIfNoEntry:false});
    if(s&&(s.isSymbolicLink()||(!s.isDirectory()&&(s.nlink!==1||!s.isFile()))))throw Error('제한 파일');
  }
}
export function snapshot(cwd,provider,file){
  const parts=file.replaceAll('\\','/').split('/');
  if(parts.some(s=>!s||s.startsWith('.')||/[:\x00-\x1f]|[. ]$/.test(s)||/^(id_rsa|id_ed25519|credentials|secrets?)(\.|$)|\.(pem|key|pfx|p12|kdbx)$/i.test(s)))
    throw Error('민감하거나 허용되지 않은 경로입니다.');
  const allow=policy(provider).sandboxFiles;
  if(allow!==undefined&&(!Array.isArray(allow)||!allow.includes(parts.join('/'))))throw Error('사용자 허용 목록에 없는 파일입니다.');
  const root=fs.realpathSync(cwd);
  let target=root;
  for(const part of parts){
    target=path.join(target,part);
    if(fs.lstatSync(target).isSymbolicLink())throw Error('링크는 허용되지 않습니다.');
  }
  if(fs.realpathSync(target)!==target)throw Error('실제 파일 경로를 확인하세요.');
  if(!fs.statSync(target).isFile())throw Error('일반 파일만 허용합니다.');
  const fd=fs.openSync(target,'r');
  try{
    const stat=fs.fstatSync(fd);
    if(!stat.isFile()||stat.nlink!==1||stat.size>65536)throw Error('64KiB 이하 일반 파일만 허용합니다.');
    const buf=Buffer.alloc(65537);
    const n=fs.readSync(fd,buf,0,buf.length,0);
    if(n!==stat.size||buf.subarray(0,n).includes(0))throw Error('변경 중이거나 바이너리 파일입니다.');
    return mask(new TextDecoder('utf8',{fatal:true}).decode(buf.subarray(0,n)));
  }finally{fs.closeSync(fd);}
}
