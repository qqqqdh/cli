// Runs calls against the JavaScript modules. stdin: [[name, ...args], ...], stdout: results.
import fs from 'node:fs';
import path from 'node:path';
import {pathToFileURL} from 'node:url';
import {stripVTControlCharacters} from 'node:util';
const load=n=>import(pathToFileURL(path.join(process.argv[2],n+'.js')).href);
const [P,R,E,L,C]=await Promise.all(['providers','runtime','editSession','live','modelCatalog'].map(load));
class Broken extends Error{}
const attempt=async f=>{try{return [await f()??null,''];}catch(e){if(e instanceof Broken)throw e;return [null,e.message];}};
const env=(o={})=>{for(const [k,v] of Object.entries(o))if(v==null)delete process.env[k];else process.env[k]=v;};
// Runs a call and aborts it shortly after the fake program reported that it hangs. The timer
// lives no longer than the call. Anything but that cancellation is Broken, which ends the worker
// after the program ended, so that it cannot pass for the expected cancellation.
const hung=async(on,run)=>{
  if(!on)return run();
  const c=new AbortController(),file=process.env.FAKE_LOG+'.hang',start=Date.now(),wait=Number(process.env.FAKE_WAIT);
  let timer,busy,error;
  const poll=()=>{
    try{fs.unlinkSync(file);timer=setTimeout(()=>c.abort(),200);}catch(e){
      // Windows refuses while the program still has the new file open.
      const missing=e.code==='ENOENT',now=Date.now();
      const left=missing?start+(wait||30_000)-now:(busy??=now)+(wait||5_000)-now;
      if(left>0&&(missing||['EBUSY','EPERM','EACCES'].includes(e.code)))timer=setTimeout(poll,10);
      else c.abort(new Broken(missing?'the program did not report that it hangs':'the report of the program cannot be deleted',{cause:e}));
    }
  };
  timer=setTimeout(poll,10);
  try{await run(c.signal);}catch(e){error=e;}finally{clearTimeout(timer);}
  if(c.signal.aborted&&error===c.signal.reason)throw error;
  throw new Broken('the call ended without the cancellation',{cause:error});
};
// Node changed its pattern between 24.19 and 24.21, and Go follows the new one. Compare with
// Node itself where it has that pattern, and with a copy of it on older versions.
const ansi=/(?:\u001B\][\s\S]*?(?:\u0007|\u001B\u005C|\u009C))|[\u001B\u009B][[\]()#;?]*(?:\d{1,4}(?:[;:]\d{0,4})*)?[\dA-PR-TZcf-nq-uy=><~]/g;
const strip=stripVTControlCharacters('\u001B] \u0007')===''?stripVTControlCharacters:s=>s.replace(ansi,'');
// close() does not wait for the program, so keep its end.
class Live extends L.Live{
  close(e){
    const p=this.child;
    if(p?.pid&&p.exitCode===null&&p.signalCode===null)this.ended=new Promise(done=>p.once('exit',done));
    super.close(e);
  }
}
const api={
  strip:list=>list.map(s=>strip(s)),
  invocation:list=>Promise.all(list.map(([p,access,model,effort,prompt,ms])=>attempt(()=>{
    const {args,input}=P.invocation(p,{model,effort,access,prompt,timeoutMs:ms});return {args,input};}))),
  container:async list=>{const out=[];for(const [vars,p,access,cwd] of list){env(vars);out.push(await attempt(()=>P.executable(p,access,cwd)));}
    env({OLLACODE_CLI_ISOLATION:null,OLLACODE_DOCKER_NETWORK:null});return out;},
  missing:list=>list.map(([p,help])=>R.missingFlags(p,help)),
  stream:list=>list.map(parts=>{let out='';const send=E.answerStream(s=>out+=s);for(const s of parts)send(s);return out;}),
  reply:list=>Promise.all(list.map(({text,parts,tools,usage})=>attempt(async()=>{
    const shown=[];
    const session={request:async(m,t,c,print)=>{for(const s of parts)print(s);return {text,usage};}};
    for await(const c of P.cliChat('claude',{messages:[],tools,session,preview:s=>shown.push(s)}))return [c,shown.join('')];}))),
  catalog:list=>list.map(([p,data])=>C.parseCatalog(p,p==='codex'?JSON.parse(data):data).map(m=>{
    if(m.variants&&!Object.keys(m.variants).length)delete m.variants;return m;})),
  choose:async list=>{const out=[];for(const {provider,current,effort,models,failed,quick,picks} of list){
    const asked=[],left=[...picks];
    const editor={select:(title,rows,{initial})=>{asked.push([title,rows,initial]);return Math.min(left.shift(),rows.length-1);}};
    const load=async()=>{if(failed)throw Error('x');return models;};
    out.push([...await attempt(()=>C.chooseModel(editor,provider,current||undefined,effort||undefined,load,quick||undefined)),asked]);
  }return out;},
  chat:async(vars,list)=>{env(vars);const out=[];for(const c of list){
    env({FAKE_CASE:JSON.stringify({...c,prompt:undefined})});
    out.push(await attempt(()=>hung(c.cancel,async signal=>{
      if(c.access)return P.runCli(c.provider,{prompt:c.prompt,access:c.access,cwd:process.cwd(),model:c.model,effort:c.effort,signal});
      for await(const m of P.cliChat(c.provider,{messages:[{role:'user',content:'안녕'}],tools:[{function:{name:'read_file'}}],model:c.model,effort:c.effort,
        signal},process.cwd()))return m;})));
  }return out;},
  live:async(vars,{provider,model,effort,asks})=>{env(vars);const live=new Live(provider,model,undefined,effort),out=[];
    try{for(const [text,cancel] of asks){
      const shown=[];
      const r=await attempt(()=>hung(cancel,signal=>live.ask(text,s=>shown.push(s),signal)));
      out.push([...r,shown,r[1]?null:live.lastUsage,!!live.child]);
    }}finally{live.close();await live.ended;}
    return out;},
  session:async(vars,provider,turns)=>{env(vars);const session=new E.EditSession(provider),out=[];
    for(const {messages,tools} of turns){
      const shown=[];
      out.push([...await attempt(async()=>{for await(const c of P.cliChat(provider,{messages,tools,session,preview:s=>shown.push(s)}))return c;}),shown.join('')]);
    }
    session.reset();return out;},
};
let input='';for await(const part of process.stdin.setEncoding('utf8'))input+=part;
const out=[];
for(const [name,...args] of JSON.parse(input))out.push(await api[name](...args)??null);
process.stdout.write(JSON.stringify(out));
