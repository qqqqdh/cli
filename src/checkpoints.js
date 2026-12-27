import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { randomUUID } from 'node:crypto';
import { storage } from './trust.js';

export function checkpoint(cwd,arg='list') {
  const store=storage(cwd,'checkpoints');
  if(arg==='list') return fs.existsSync(store)?fs.readdirSync(store).filter(n=>!n.endsWith('.tmp')).sort().reverse().join('\n'):'저장된 체크포인트 없음';
  const save=arg==='save';
  if(!save && !/^restore \d{13}-[a-f0-9]{8}$/.test(arg)) throw Error('/checkpoint save | list | restore ID');
  const id=save?Date.now()+'-'+randomUUID().slice(0,8):arg.slice(8);
  const snapshot=path.join(store,id);
  if(!save){
    if(!fs.existsSync(snapshot)) throw Error('체크포인트를 찾지 못했습니다.');
    const out=path.join(storage(cwd,'recovered'),id+'-'+randomUUID().slice(0,8));
    // Node 22.24 on Windows can crash in the unfiltered native copy on Korean paths.
    fs.cpSync(snapshot,out,{recursive:true,errorOnExist:true,force:false,filter(file){
      const stat=fs.lstatSync(file);
      if(!stat.isDirectory()&&!stat.isFile())throw Error('체크포인트 링크 또는 특수 파일 거부');
      return true;
    }});
    return out;
  }
  const git=(...args)=>execFileSync('git',args,{cwd,windowsHide:true,encoding:'utf8',maxBuffer:32*1024*1024});
  if(git('rev-parse','--show-prefix').trim()) throw Error('Git 저장소 루트에서 실행하세요.');
  const files=git('ls-files','--cached','--others','--exclude-standard','-z').split('\0').filter(Boolean);
  const staging=snapshot+'.tmp';
  fs.mkdirSync(staging,{recursive:true,mode:0o700});
  try {
    for(const rel of new Set(files)){
      const src=path.join(cwd,rel), dst=path.join(staging,rel);
      const stat=fs.lstatSync(src,{throwIfNoEntry:false});
      if(!stat) continue;
      if(!stat.isFile() || path.relative(fs.realpathSync(cwd),fs.realpathSync(src)).startsWith('..')) throw Error('링크 또는 하위 저장소 확인 필요 · '+rel);
      fs.mkdirSync(path.dirname(dst),{recursive:true});
      fs.copyFileSync(src,dst,fs.constants.COPYFILE_EXCL);
    }
    fs.renameSync(staging,snapshot);
    return id;
  } finally { fs.rmSync(staging,{recursive:true,force:true}); }
}
