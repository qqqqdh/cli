// Client for ollacode-core. There is deliberately no JavaScript fallback: when the
// core is missing, mismatched or lost, the call fails and is never replayed.
import fs from 'node:fs';
import path from 'node:path';
import {spawn} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {fileURLToPath} from 'node:url';
import {VERSION} from './help.js';

export const PROTOCOL=1;
export const corePath=()=>fileURLToPath(new URL(`../bin/ollacode-core-${process.platform}-${process.arch}${process.platform==='win32'?'.exe':''}`,import.meta.url));
/** npm archives packed on Windows lose the executable bit. */
export function makeExecutable(file){
  if(process.platform!=='win32')try{fs.accessSync(file,fs.constants.X_OK);}catch{fs.chmodSync(file,0o755);}
}
const fail=(message,code)=>Object.assign(Error(message),code?{code}:{});
const missing=file=>fail('Go 코어 누락 · '+file+' · 패키지를 다시 설치하거나 npm run build:core 를 실행하세요.','CORE_MISSING');

export class Core{
  constructor({file=corePath(),args=[],version=VERSION,confirm,onEvent}={}){
    Object.assign(this,{file,args,version,confirm,onEvent});
    this.session=randomUUID();
    this.pending=new Map();
    this.asking=new Map(); // runId → the dialog of that run
    this.id=0;
    this.mcp=null; // the McpManager whose servers this core runs
  }
  start(){
    // A new call may start a new core after a crash; the failed call itself stays failed.
    return this.ready??=this.open().catch(e=>{this.close();throw e;});
  }
  async open(){
    if(!fs.existsSync(this.file))throw missing(this.file);
    makeExecutable(this.file);
    // run_shell inherits this environment, as it did when Node started the shell.
    const child=this.child=spawn(this.file,this.args,{cwd:path.dirname(this.file),windowsHide:true,stdio:['pipe','pipe','pipe']});
    let rest=[],stderr='';
    const lost=reason=>this.lose(child,fail('Go 코어 연결 끊김 · '+reason+(stderr?' · '+stderr.trim():''),'CORE_LOST'));
    child.once('error',e=>lost(e.message));
    child.once('close',(code,signal)=>lost('종료 '+(signal??code)));
    child.stdin.on('error',()=>{}); // reported through close
    child.stderr.on('data',b=>{stderr=(stderr+b).slice(-500);});
    child.stdout.on('data',b=>{
      for(let i;(i=b.indexOf(10))>=0;b=b.subarray(i+1)){
        const line=Buffer.concat([...rest,b.subarray(0,i)]).toString();
        rest=[];
        let m;
        try{m=JSON.parse(line);}catch{child.kill();return lost('응답 형식 오류');}
        this.receive(child,m);
      }
      if(b.length)rest.push(b);
    });
    this.hold(false);
    const info=await this.request('initialize',{protocolVersion:PROTOCOL,clientVersion:this.version},15000);
    if(info.protocolVersion!==PROTOCOL||info.coreVersion!==this.version)throw fail('Go 코어 버전 불일치 · '+info.coreVersion,'CORE_VERSION');
    this.info=info;
    return this;
  }
  /** Keep Node alive only while an answer is outstanding. */
  hold(on){
    const c=this.child;
    if(!c)return;
    for(const s of [c,c.stdin,c.stdout,c.stderr])s[on?'ref':'unref']?.();
  }
  send(message){this.child?.stdin.write(JSON.stringify({jsonrpc:'2.0',...message})+'\n');}
  request(method,params,timeout=0){
    return new Promise((resolve,reject)=>{
      if(!this.child)return reject(fail('Go 코어 연결 끊김','CORE_LOST'));
      const id=++this.id;
      const timer=timeout&&setTimeout(()=>{
        // The outcome is unknown, so drop the connection instead of trusting a late answer.
        this.lose(this.child,fail('Go 코어 응답 시간 초과 · '+method,'CORE_TIMEOUT'));
      },timeout);
      this.pending.set(id,{resolve,reject,timer});
      this.hold(true);
      this.send({id,method,params});
    });
  }
  settle(id){
    const p=this.pending.get(id);
    if(!p)return;
    clearTimeout(p.timer);
    this.pending.delete(id);
    if(!this.pending.size)this.hold(false);
    return p;
  }
  receive(child,m){
    if(child!==this.child)return;
    if(m.method==='event')return this.onEvent?.(m.params);
    if(m.method==='mcp.status')return this.mcp?.receive(m.params);
    if(m.method==='ui.confirm')return void this.ask(child,m);
    if(m.method)return this.send({id:m.id,error:{code:-32601,message:'지원하지 않는 호출'}});
    const p=this.settle(m.id);
    if(!p)return;
    if(!m.error)return p.resolve(m.result);
    const code={[-32001]:'CORE_VERSION',[-32003]:'PLAN_INVALID',[-32004]:'CANCELLED',[-32005]:'DENIED'}[m.error.code];
    p.reject(Object.assign(fail(m.error.message,m.error.data?.code??code),{data:m.error.data}));
  }
  async ask(child,{id,params}){
    let answer={allow:false};
    try{answer=await (this.asking.get(params.runId)??this.confirm)?.(params)??answer;}catch{/* a broken dialog is a refusal */}
    if(child===this.child)this.send({id,result:{planId:params.planId,allow:answer.allow===true,always:answer.always===true,reason:answer.reason}});
  }
  lose(child,error){
    if(child!==this.child)return;
    this.child=this.ready=null;
    for(const s of [child,child.stdin,child.stdout,child.stderr])s.unref?.();
    child.stdin.destroy();
    child.kill();
    this.mcp?.lost();
    for(const [id] of this.pending)this.settle(id).reject(error);
  }
  close(){if(this.child)this.lose(this.child,fail('Go 코어 종료','CORE_LOST'));}

  async plan(tool,args,{cwd,fast=false,runId=randomUUID(),session=this.session,provider,mode,restricted}){
    await this.start();
    return {runId,session,...await this.request('tool.plan',{sessionId:session,runId,cwd,tool,args,fast,provider,mode,restricted},30000)};
  }
  run(planId,timeout=0,session=this.session){return this.request('tool.run',{sessionId:session,planId},timeout);}
  cancel(runId){return this.request('cancel',{runId},5000);}
  /** Forgets approvals and unused plans. Without a running core there is nothing to forget. */
  reset(session){if(this.child)this.request('session.reset',{sessionId:session},5000).catch(()=>{});}

  /** Runs a plan. `confirm` answers the question if the core asks one. */
  async finish(plan,{signal,timeout=0,confirm}={}){
    let dialog;
    if(confirm)this.asking.set(plan.runId,q=>dialog=confirm(q));
    const abort=()=>this.cancel(plan.runId).catch(()=>{});
    try{
      if(signal?.aborted){await abort();signal.throwIfAborted();}
      signal?.addEventListener('abort',abort,{once:true});
      return await this.run(plan.planId,plan.decision==='ask'?0:timeout,plan.session);
    }catch(e){
      // A stopped command still reports what it printed.
      if(e.code==='CANCELLED'&&e.data?.text)return {text:e.data.text,isError:true};
      await dialog?.catch(()=>{}); // never leave a question open behind an error
      signal?.throwIfAborted();
      throw e;
    }finally{
      signal?.removeEventListener('abort',abort);
      this.asking.delete(plan.runId);
    }
  }
  async call(tool,args,{signal,timeout=30000,...ctx}){
    signal?.throwIfAborted();
    const plan=await this.plan(tool,args,ctx);
    if(plan.decision==='deny')throw fail(plan.reason,plan.code);
    return (await this.finish(plan,{signal,timeout})).text;
  }
}
/** Runs a server of the core on this terminal's or client's stdio, until its input ends. */
export async function serve(...args){
  const file=corePath();
  if(!fs.existsSync(file))throw missing(file);
  makeExecutable(file);
  const child=spawn(file,args,{windowsHide:true,stdio:'inherit'});
  // A client may end this process instead of closing its input; the server must not stay.
  const signals=['SIGINT','SIGTERM','SIGHUP'],end=s=>child.kill(s);
  for(const s of signals)process.on(s,end);
  try{
    return await new Promise((resolve,reject)=>child.once('error',reject).once('close',code=>resolve(code??1)));
  }finally{for(const s of signals)process.off(s,end);}
}
let shared;
export const core=()=>shared??=new Core();
