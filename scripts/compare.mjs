import {runCli,cliChat} from '../src/providers.js';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
const prompt='Go code review. func max(a []int) int { m:=0; for _,v:=range a {if v>m {m=v}}; return m }. For input []int{-5,-3,-8} give actual and correct maximum and a nonempty-input fix. Reply JSON only with keys actual (number), expected (number), init (Go initializer for m without spaces).';
const cases=[
 ['claude','sonnet','high'],['codex','gpt-6.3-astra','medium'],
 ['antigravity','gemini-4-neon-medium','medium'],['ollacode','gpt-6.3-astra','medium']
];
const results=[];
for(const [provider,model,effort] of cases){
  const cwd=fs.mkdtempSync(path.join(os.tmpdir(),'olla-compare-'));
  const start=Date.now();
  try{
    let text='';
    if(provider==='ollacode'){
      for await(const event of cliChat('codex',{messages:[{role:'user',content:prompt}],model,effort},cwd))text+=event.message.content;
    }else text=(await runCli(provider,{model,effort,cwd,prompt})).text;
    const answer=JSON.parse(text.match(/\{[^{}]*\}/)?.[0]??'{}');
    const pass=answer.actual===0&&answer.expected===-3&&['a[0]','m:=a[0]'].includes(answer.init?.replace(/\s/g,''));
    results.push({provider,model,effort,pass,ms:Date.now()-start,answer});
  }catch(e){results.push({provider,model,pass:false,error:e.message.slice(0,150)})}
  finally{fs.rmSync(cwd,{recursive:true,force:true})}
}
console.log(JSON.stringify({prompt,results},null,2));
if(results.some(r=>!r.pass))process.exitCode=1;
