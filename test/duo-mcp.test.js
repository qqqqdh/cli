// The built-in duo server as the product runs it: agent → Go core → ollacode-core duo-mcp.
import assert from 'node:assert/strict';
import {spawn} from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import {test,after} from 'node:test';
import {setTimeout as wait} from 'node:timers/promises';
import {fileURLToPath} from 'node:url';
const home=fs.realpathSync.native(fs.mkdtempSync(path.join(os.tmpdir(),'ollacode-duo-mcp-')));
process.env.HOME=process.env.USERPROFILE=home; // before the core starts and config.js is read
delete process.env.OLLAMA_HOST;

// Plays Ollama. The architect writes a.txt; the reviewer never finishes its editing stage.
const asked=[];let hang=true;
const models=http.createServer(async(req,res)=>{
  let body='';for await(const b of req)body+=b;
  const {model,format}=JSON.parse(body),edits=!!format.properties.writes;
  asked.push(model+(edits?' edit':' read'));
  if(model==='second'&&edits&&hang)return;
  const reply={status:'OK',report:model+' 완료',paths:[],
    ...(format.properties.architectFiles?{architectFiles:['a.txt'],reviewerFiles:['b.txt']}:{}),
    ...(edits?{writes:[{path:model==='first'?'a.txt':'b.txt',content:model}]}:{})};
  if(format.properties.status.enum.includes('APPROVED'))reply.status='APPROVED';
  res.setHeader('content-type','application/json');
  res.end(JSON.stringify({done:true,message:{content:JSON.stringify(reply)},prompt_eval_count:1,eval_count:1}));
});
await new Promise(r=>models.listen(0,'127.0.0.1',r));
fs.mkdirSync(path.join(home,'.ollacode'));
fs.writeFileSync(path.join(home,'.ollacode','config.json'),JSON.stringify({ollamaHost:'http://127.0.0.1:'+models.address().port}));

const [{Agent},{loadConfig},{McpManager},{core,corePath}]=await Promise.all(['agent','config','mcp','core'].map(n=>import(`../src/${n}.js`)));
after(async()=>{core().close();models.closeAllConnections();models.close();await fs.promises.rm(home,{recursive:true,force:true,maxRetries:8,retryDelay:100});});
const until=async(what,ok)=>{for(let i=0;i<400;i++){if(ok())return;await wait(25);}assert.fail(what);};
const goal={goal:'a와 b를 만들어줘',architect:'ollama/first',reviewer:'ollama/second'};

test('a sprint cancelled while editing keeps the edits and tells the user to look at them',async t=>{
  const cwd=path.join(home,'project');fs.mkdirSync(cwd);
  const config=loadConfig(cwd),events=[],asks=[];
  const {duo}=config.mcpServers;
  assert.deepEqual([duo.command,duo.args],[corePath(),['duo-mcp','--root',cwd]]);
  config.permissionMode='ask';
  const mcp=new McpManager(config);t.after(()=>mcp.closeAll());
  await mcp.registerAll({duo});
  const agent=new Agent({cwd,mcp,mcpServers:['duo'],config,onEvent:e=>events.push(e),skills:{list:()=>[],suggest:()=>[]},
    ui:{confirm:async q=>{asks.push(q.label);return {allow:asks.length>1};}}});
  agent.capabilities=['completion','tools'];
  await mcp.ensure('duo');
  const run=(signal=new AbortController().signal)=>agent.executeTool('mcp__duo__duo_sprint',goal,agent.buildTools().handlers,signal);

  assert.match((await run()).text,/denied/);
  assert.deepEqual([asked,fs.readdirSync(cwd)],[[],[]]); // a refusal reaches no model and no file

  const stop=new AbortController(),running=run(stop.signal);
  await until('검토자의 편집 단계에 이르지 않음',()=>asked.includes('second edit'));
  stop.abort();
  const r=await running;
  assert.equal(r.isError,true);
  assert.match(r.text,/취소[\s\S]*부분 변경[\s\S]*diff를 확인/);
  assert.match(events.findLast(e=>e.type==='tool:done').result.text,/diff를 확인/); // on the screen, too
  assert.deepEqual([fs.readdirSync(cwd),fs.readFileSync(path.join(cwd,'a.txt'),'utf8')],[['a.txt'],'first']);

  // The server goes on. The next sprint finds the file it left and completes the work.
  hang=false;fs.rmSync(path.join(cwd,'a.txt'));
  let done;
  do{await wait(50);done=await run();}while(/진행 중/.test(done.text)); // the cancelled work is still ending
  assert.equal(done.isError,false,done.text);
  assert.match(done.text,/^## 설계 및 분담 · ollama\/first[\s\S]*최종 교차 리뷰/);
  assert.deepEqual(fs.readdirSync(cwd),['a.txt','b.txt']);
});

test('ollacode duo-mcp serves other clients and ends with its input',async()=>{
  const bin=fileURLToPath(new URL('../bin/ollacode.js',import.meta.url));
  const start=root=>{const p=spawn(process.execPath,[bin,'duo-mcp','--root',root],{cwd:home,windowsHide:true});
    p.text='';p.errors='';p.stdout.on('data',b=>p.text+=b);p.stderr.on('data',b=>p.errors+=b);
    p.ended=new Promise(r=>p.once('close',r));return p;};
  const p=start('project'); // relative to the folder of the caller
  p.stdin.write(JSON.stringify({jsonrpc:'2.0',id:1,method:'initialize',params:{protocolVersion:'2025-06-18',capabilities:{},clientInfo:{name:'t',version:'1'}}})+'\n');
  await until('응답 없음',()=>p.text.includes('\n'));
  assert.equal(JSON.parse(p.text).result.serverInfo.name,'ollacode-duo');
  p.stdin.end();
  assert.equal(await Promise.race([p.ended,wait(10000,'끝나지 않음')]),0);
  const missing=start('없는 폴더');
  assert.equal(await missing.ended,1);
  assert.match(missing.errors,/duo-mcp/);
});
