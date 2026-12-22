// 데스크톱 브리지(Cli.cs가 실행하는 ollacode.mjs)의 입력·출력·승인 형식을 확인합니다.
// 파일은 이 저장소 밖에 있으므로 OLLACODE_DESKTOP 또는 상위 폴더에서 찾고, 없으면 미실행으로 남깁니다.
import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import {listen} from './listen.mjs';
import {spawn} from 'node:child_process';
const call=(name,args)=>[{message:{role:'assistant',content:'',tool_calls:[{function:{name,arguments:args}}]}}];
const say=t=>[{message:{role:'assistant',content:t}}];
const cases=[
  {name:'읽기는 승인 요청 없음',turns:[call('read_file',{path:'a.txt'}),say('끝')]},
  {name:'쓰기 승인',answers:['yes'],turns:[call('write_file',{path:'b.txt',content:'새 파일\n'}),say('끝')]},
  {name:'쓰기 거절',answers:['no'],turns:[call('write_file',{path:'a.txt',content:'x'}),say('끝')]},
  {name:'yes 이외의 답은 거절',answers:['YES'],turns:[call('write_file',{path:'a.txt',content:'x'}),say('끝')]},
  {name:'이전 대화 이어가기',messages:[{role:'user',content:'앞'},{role:'assistant',content:'뒤'},{role:'user',content:'이어서'}],turns:[say('{"confirm":"가짜"}')]},
  {name:'잘못된 provider',provider:'none',turns:[say('x')]},
];
export async function desktop(file,tree,box){
  const results=[];
  for(const c of cases){
    let turn=0;const seen=[];
    const server=http.createServer(async(q,r)=>{
      let b='';for await(const x of q)b+=x;
      if(q.url==='/api/show')return r.end(JSON.stringify({capabilities:['completion','tools'],model_info:{}}));
      if(q.url!=='/api/chat')return r.end('{"models":[{"name":"mock:1"}]}');
      const body=JSON.parse(b);if(!body.messages?.length)return r.end('{"done":true}\n');
      seen.push(body.messages.filter(m=>m.role!=='system'));
      for(const m of c.turns[Math.min(turn++,c.turns.length-1)])r.write(JSON.stringify(m)+'\n');
      r.end('{"message":{"role":"assistant","content":""},"done":true,"prompt_eval_count":1,"eval_count":1}\n');
    });
    const b=box(),host=await listen(server);
    fs.writeFileSync(path.join(b.cwd,'a.txt'),'한글');fs.mkdirSync(path.join(b.home,'.ollacode'));
    fs.writeFileSync(path.join(b.home,'.ollacode','config.json'),JSON.stringify({ollamaHost:host,model:'mock:1',showStats:false}));
    const child=spawn(process.execPath,[file],{cwd:b.cwd,env:{...b.env,OLLACODE_HOME:tree},windowsHide:true});
    const lines=[],answers=[...(c.answers??[])];let rest='',err='';
    child.stderr.on('data',x=>err+=x);
    child.stdout.setEncoding('utf8').on('data',x=>{
      const parts=(rest+x).split('\n');rest=parts.pop();
      for(const p of parts){const m=JSON.parse(p);lines.push(m);if(m.confirm!==undefined)child.stdin.write((answers.shift()??'no')+'\n');}
    });
    child.stdin.on('error',()=>{});
    child.stdin.write(JSON.stringify({provider:c.provider??'ollama',messages:c.messages??[{role:'user',content:'시작'}],duo:null,mcpPath:path.join(b.cwd,'none.exe')})+'\n');
    const timer=setTimeout(()=>child.kill(),30000);
    const code=await new Promise(k=>child.on('close',k));clearTimeout(timer);
    server.closeAllConnections();server.close();
    // Text may be split differently between runs; order against approvals must not change.
    const flow=[];for(const m of lines){const last=flow.at(-1);if(m.text!==undefined&&last?.text!==undefined)last.text+=m.text;else flow.push({...m});}
    const clean=v=>JSON.parse(JSON.stringify(v).replaceAll(JSON.stringify(JSON.stringify(b.cwd).slice(1,-1)).slice(1,-1),'<CWD>').replaceAll(JSON.stringify(b.cwd).slice(1,-1),'<CWD>'));
    results.push(clean({name:c.name,code,flow,err,seen,files:Object.fromEntries(fs.readdirSync(b.cwd).filter(f=>f!=='.ollacode').map(f=>[f,fs.readFileSync(path.join(b.cwd,f),'base64')]))}));
  }
  return results;
}
