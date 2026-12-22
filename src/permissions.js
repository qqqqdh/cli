import {createHash} from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';

export function approvalKey(cwd,provider,label,args){
  const hash=createHash('sha256').update(JSON.stringify([cwd,provider,label,args])).digest('hex');
  return label+' #'+hash;
}
export function safePath(cwd,p='.'){
  const base=fs.realpathSync(cwd);
  const rel=path.relative(path.resolve(cwd),path.resolve(cwd,p));
  if(path.isAbsolute(rel)||rel.split(path.sep).includes('..'))throw Error('작업 폴더 외부 경로');
  let target=base;
  for(const part of rel.split(path.sep).filter(Boolean)){
    if(part==='..'||/[:\x00-\x1f]|[. ]$|^(\.git|\.ssh|\.aws|\.env(?:\..*)?|id_rsa|id_ed25519|credentials|secrets?)(\.|$)|\.(pem|key|pfx|p12|kdbx)$/i.test(part))
      throw Error('작업 폴더 외부 또는 민감한 경로');
    target=path.join(target,part);
    const st=fs.lstatSync(target,{throwIfNoEntry:false});
    if(st&&(st.isSymbolicLink()||(!st.isDirectory()&&(!st.isFile()||st.nlink!==1))))throw Error('링크 또는 특수 파일 차단');
  }
  return target;
}
export function cleanEnv(home){
  const env={HOME:home,USERPROFILE:home};
  for(const k of ['PATH','SystemRoot','ComSpec','PATHEXT','TEMP','TMP','LANG'])if(process.env[k])env[k]=process.env[k];
  return env;
}
