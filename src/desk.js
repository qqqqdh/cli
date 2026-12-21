import { execFile } from 'node:child_process';
import { promisify, stripVTControlCharacters } from 'node:util';
import path from 'node:path';
import fs from 'node:fs';
const exec=promisify(execFile);
export async function gitPanel(cwd,arg='status',confirm=async()=>false) {
  const git=async(...args)=>(await exec('git',['--literal-pathspecs','-c','core.quotePath=false',...args],
    {cwd,windowsHide:true,timeout:20000,maxBuffer:4194304})).stdout;
  const action=/^(stage|unstage) (.+)$/.exec(arg);
  if(action){
    const [,verb,file]=action;
    const relative=path.relative(cwd,path.resolve(cwd,file));
    if(!relative || relative.split(path.sep)[0]==='..' || path.isAbsolute(relative) ||
        fs.lstatSync(path.join(cwd,relative),{throwIfNoEntry:false})?.isDirectory())
      throw Error('작업 폴더 안의 파일 하나를 지정하세요.');
    if(!await confirm(verb+' · '+relative)) return '취소됨';
    if(verb==='stage') await git('add','--',relative);
    else {
      let unborn=false;
      try { await git('rev-parse','--verify','HEAD'); } catch { unborn=true; }
      if(unborn) await git('rm','--cached','--',relative);
      else await git('restore','--staged','--',relative);
    }
  } else if(arg==='log') return stripVTControlCharacters(await git('log','--oneline','-20'));
  else if(arg!=='status') throw Error('/git status | log | stage 파일 | unstage 파일');
  return stripVTControlCharacters(await git('status','--short','--branch'));
}

export class Jobs {
  jobs=[];
  next=1;
  start(title,run) {
    const controller=new AbortController();
    const finished=this.jobs.filter(j=>j.end);
    if(finished.length>=50)this.jobs=this.jobs.filter(j=>!j.end||j.id>finished.at(-50).id);
    const job={id:this.next++,title:title.slice(0,60),start:Date.now(),state:'진행',controller,lines:[]};
    this.jobs.push(job);
    job.done=Promise.resolve().then(()=>run(controller.signal,line=>{job.lines.push(String(line).slice(0,16000));if(job.lines.length>100)job.lines.shift();}))
      .then(()=>{job.state=controller.signal.aborted?'취소':'완료';},e=>{
        job.state=controller.signal.aborted?'취소':'실패';
        job.lines.push(e.message);
      }).finally(()=>{job.end=Date.now();});
    return job.id;
  }
  get(id) {
    const job=this.jobs.find(j=>j.id===Number(id));
    if(!job) throw Error('/jobs 에서 작업 번호를 확인하세요.');
    return job;
  }
  list() {
    return this.jobs.map(j=>'#'+j.id+' '+j.state+' · '+Math.floor(((j.end||Date.now())-j.start)/1000)+'초 · '+j.title).join('\n') || '작업 없음';
  }
  async stop(id) {
    const selected=id===undefined?this.jobs:[this.get(id)];
    for(const j of selected) if(!j.end) j.controller.abort();
    await Promise.all(selected.map(j=>j.done));
  }
}
