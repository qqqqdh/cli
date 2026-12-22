import fs from 'node:fs';
import path from 'node:path';
import {execFileSync} from 'node:child_process';
const secured=new Set();
export function privateDirectory(dir){
  if(secured.has(dir)&&fs.existsSync(dir))return;
  fs.mkdirSync(dir,{recursive:true,mode:0o700});
  if(fs.lstatSync(dir).isSymbolicLink())throw Error('세션 폴더 링크 거부');
  if(process.platform==='win32'){
    const run=(name,args)=>execFileSync(path.join(process.env.SystemRoot,'System32',name+'.exe'),args,{encoding:'utf8',windowsHide:true,timeout:8000,stdio:'pipe'});
    const sid=run('whoami',['/user','/fo','csv','/nh']).match(/S-1-\d+(?:-\d+)+/)?.[0];
    if(!sid)throw Error('Windows 사용자 확인 실패');
    run('icacls',[dir,'/inheritance:r','/grant:r','*'+sid+':(OI)(CI)F','*S-1-5-18:(OI)(CI)F']);
  }else fs.chmodSync(dir,0o700);
  secured.add(dir);
}
export function archiveOlder(dir,limit=30,eligible=()=>true){
  const files=fs.readdirSync(dir).filter(n=>/^[a-f0-9]{8}\.json$/.test(n))
    .map(n=>({n,time:fs.lstatSync(path.join(dir,n),{throwIfNoEntry:false})?.mtimeMs||0}))
    .sort((a,b)=>b.time-a.time);
  if(files.length<=limit)return;
  const old=files.filter(({n})=>eligible(n)).slice(limit);
  if(!old.length)return;
  const archive=path.join(dir,'archive');
  privateDirectory(archive);
  for(const {n,time} of old){
    for(const name of [n+'.previous',n]){
      const file=path.join(dir,name),dest=path.join(archive,time+'-'+name);
      const st=fs.lstatSync(file,{throwIfNoEntry:false});
      if(st?.isFile()&&!fs.existsSync(dest)&&st.mtimeMs<=time)fs.renameSync(file,dest);
    }
  }
}
