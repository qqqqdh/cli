import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import assert from 'node:assert/strict';
const home=fs.mkdtempSync(path.join(os.tmpdir(),'ollacode-soak-'));
process.env.HOME=process.env.USERPROFILE=home;
const {Jobs}=await import('../src/desk.js');
const {saveSession,newSession,listSessions}=await import('../src/sessions.js');
const {track,meter,usage}=await import('../src/usage.js');
const {contextMessages,estimatedTokens}=await import('../src/context.js');
try{
  const {Scrollback}=await import('../src/scrollback.js');
  const scroll=new Scrollback({});
  const start=Date.now();
  const samples=[];
  function sample(i){
    global.gc?.();
    const {heapUsed,rss}=process.memoryUsage();
    samples.push({i,heapMiB:Math.round(heapUsed/1048576),rssMiB:Math.round(rss/1048576)});
  }
  const count=Number(process.env.OLLACODE_SOAK_TURNS||1000);
  assert.ok(Number.isSafeInteger(count)&&count>=10);
  const s=newSession(home,'test');
  s.messages=[{role:'system',content:'system'}];
  for(let i=1;i<=count;i++){
    const jobs=new Jobs();
    jobs.start('worker',async(signal,report)=>report('ok'));
    jobs.start('cancel',async signal=>signal.throwIfAborted());
    await jobs.stop(2);
    await jobs.jobs[0].done;
    assert.equal(jobs.get(1).state,'완료');
    assert.equal(jobs.get(2).state,'취소');
    s.messages.push({role:'user',content:'한글 '+i},{role:'assistant',content:'reply '+i});
    if(i%50===0)s.checkpoint={end:s.messages.length-2,summary:'summary '+i};
    assert.ok(estimatedTokens(contextMessages(s.messages,s.checkpoint))<5000);
    await track(home,'soak',async()=>meter('mock','fixture',{input_tokens:1,output_tokens:2}));
    scroll.append('작업 '+i+'\n응답 '+i);
    if(i%1000===0||i===count)sample(i);
    assert.ok(scroll.lines.length<=6000);
    if(i%50===0||i===count){
      saveSession(s);
      assert.equal(listSessions(home)[0].messages.length,i*2);
    }
  }
  assert.equal(usage(home,'all').match(/soak/g)?.length,count);
  console.log(JSON.stringify({samples,scrollLines:scroll.lines.length,turns:count,jobs:count*2,elapsedMs:Date.now()-start,heapMiB:Math.round(process.memoryUsage().heapUsed/1048576)}));
}finally{fs.rmSync(home,{recursive:true,force:true});}
