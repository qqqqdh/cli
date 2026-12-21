import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import { createHash } from 'node:crypto';

export function projectKey(cwd) {
  const root = fs.realpathSync(cwd);
  return createHash('sha256').update(process.platform==='win32'?root.toLowerCase():root).digest('hex');
}
export const storage = (cwd,kind) => path.join(os.homedir(),'.ollacode',kind,kind==='teams'?projectKey(cwd).slice(0,16):projectKey(cwd));
function stamp(cwd) {
  const file=path.join(cwd,'.ollacode','config.json');
  return createHash('sha256').update(fs.existsSync(file)?fs.readFileSync(file):'').digest('hex');
}
export function trusted(cwd) {
  try { return fs.readFileSync(storage(cwd,'trust'),'utf8')===stamp(cwd); }
  catch { return false; }
}
export function trust(cwd, action) {
  const file=storage(cwd,'trust');
  if(action==='allow'){
    fs.mkdirSync(path.dirname(file),{recursive:true,mode:0o700});
    fs.writeFileSync(file,stamp(cwd),{mode:0o600});
  } else if(action==='revoke') fs.rmSync(file,{force:true});
  else if(action && action!=='status') throw Error('ollacode trust [allow|revoke|status]');
  return cwd+' · '+(trusted(cwd)?'프로젝트 설정 허용':'프로젝트 설정 무시')+' · 승인 권한은 사용자 설정을 따릅니다.';
}
