import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
const home=fs.mkdtempSync(path.join(os.tmpdir(),'olla-crash-'));
process.env.HOME=process.env.USERPROFILE=home;
test.after(()=>fs.rmSync(home,{recursive:true,force:true}));
test('encrypted request survives process death and ignores live owners',async t=>{
  const {Recovery}=await import('../src/pending.js');
  const log=new Recovery(home);
  const child=spawn(process.execPath,['--input-type=module','-e',[
    "import {Recovery} from './src/pending.js';",
    "const r=new Recovery(process.env.HOME);r.save('기록 확인',['다음 작업'],'session');",
    "console.log('ready');setInterval(()=>{},1000);"
  ].join('\n')],{stdio:['ignore','pipe','inherit'],windowsHide:true});
  t.after(()=>{if(child.exitCode===null&&!child.killed)child.kill()});
  const exit=once(child,'exit');
  await Promise.race([once(child.stdout,'data'),exit.then(()=>{throw Error('child exited')})]);
  assert.deepEqual(log.list(),[]);
  child.kill('SIGKILL');await exit;
  const [saved]=log.list();
  assert.equal(saved.request,'기록 확인');
  assert.deepEqual(saved.items,['다음 작업']);
  assert.ok(!fs.readFileSync(saved.file,'utf8').includes('기록 확인'));
});
test('audit counts cache once and labels unmeasured calls',async()=>{
  const {track,meter,usage}=await import('../src/usage.js');
  await track(home,'measured',async()=>meter('claude','local',{input_tokens:2,cache_read_input_tokens:3,output_tokens:1}));
  await track(home,'missing',async()=>meter('antigravity','test',{}));
  assert.match(usage(home,'audit'),/6 토큰 · 기록 합계 일치/);
  assert.match(usage(home,'audit'),/측정 누락 1건/);
});

test('usability study excludes skipped cases',async()=>{
  const {summarize,scenarios}=await import('../src/evaluate.js');
  const rows=scenarios.map(()=>({result:'s',ease:1}));
  assert.equal(summarize(rows).ease,null);
  rows[0]={result:'y',ease:4};
  assert.equal(summarize(rows).ease,4);
  assert.equal(summarize(rows).success,1);
});
