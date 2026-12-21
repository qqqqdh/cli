import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {gitPanel,Jobs} from '../src/desk.js';
import {estimatedTokens} from '../src/context.js';
import {compactTools} from '../src/economy.js';

const count=Number(process.env.OLLACODE_BENCH_FILES||2000);
assert.ok(Number.isSafeInteger(count)&&count>=100&&count<=50000);
const root=fs.mkdtempSync(path.join(os.tmpdir(),'ollacode-bench-'));
const git=(...args)=>execFileSync('git',args,{cwd:root,encoding:'utf8',timeout:120000});
const time=async fn=>{
  const start=performance.now();
  await fn();
  return Math.round(performance.now()-start);
};
try{
  git('init','-q');
  git('config','core.autocrlf','false');
  const setupMs=await time(async()=>{
    for(let i=0;i<count;i++){
      const dir=path.join(root,'module-'+Math.floor(i/100));
      if(i%100===0)fs.mkdirSync(dir);
      fs.writeFileSync(path.join(dir,i+'.js'),'export const n='+i+';\n');
    }
    git('add','.');
    git('-c','user.name=test','-c','user.email=test@example.org','-c','commit.gpgsign=false','commit','-qm','fixture');
  });
  for(let i=0;i<100;i++)fs.appendFileSync(path.join(root,'module-0',i+'.js'),'// 한글\n');
  const statusMs=[];
  for(let i=0;i<5;i++)statusMs.push(await time(async()=>{
    const result=await gitPanel(root,'status');
    assert.equal(result.split('\n').filter(line=>line.startsWith(' M ')).length,100);
  }));
  const history=Array.from({length:2000},(_,i)=>({role:'tool',content:i+' '+'output '.repeat(600)}));
  history.push({role:'user',content:'next'});
  const before=estimatedTokens(history);
  let after;
  const compactMs=await time(async()=>{after=estimatedTokens(compactTools(history));});
  assert.ok(after<before&&estimatedTokens(history)===before);
  const jobs=new Jobs();
  const jobsMs=await time(async()=>{
    for(let i=0;i<10000;i++)await jobs.get(jobs.start('queued',async()=>{})).done;
    assert.equal(jobs.jobs.length,50);
  });
  console.log(JSON.stringify({node:process.version,platform:process.platform,files:count,setupMs,statusMs,
    previousToolResults:2000,estimatedBefore:before,estimatedAfter:after,compactMs,jobs:10000,jobsMs,
    heapMiB:Math.round(process.memoryUsage().heapUsed/1048576)}));
}finally{fs.rmSync(root,{force:true,recursive:true});}
