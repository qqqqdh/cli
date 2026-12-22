import fs from 'node:fs';
import path from 'node:path';
import {spawn} from 'node:child_process';
import {createInterface} from 'node:readline';
import {stripVTControlCharacters as clean} from 'node:util';
import {CONFIG_DIR} from './config.js';
import {checkLaunch} from './runtime.js';
import {permit,mask} from './guard.js';
import {executable,invocation} from './providers.js';
import {readOnlyCodexArgs} from './readOnlyCodex.js';
import {meter,reserve} from './usage.js';

export class Live {
  constructor(provider,model,command,effort){
    if(!['codex','claude','antigravity'].includes(provider))throw Error('/live claude|codex|antigravity 요청');
    Object.assign(this,{provider,model,command,effort});
  }
  async open(signal){
    const provider=this.provider;
    const [cmd,...prefix]=this.command??executable(provider);
    if(!this.command)await checkLaunch(provider,cmd,prefix,signal);
    const cwd=path.join(CONFIG_DIR,'provider-workspaces',provider);
    fs.mkdirSync(cwd,{recursive:true,mode:0o700});
    let args=invocation(provider,{access:'model',model:this.model,effort:this.effort,prompt:''}).args;
    if(provider==='claude'){
      args[args.indexOf('--output-format')+1]='stream-json';
      args.push('--verbose','--include-partial-messages','--input-format','stream-json');
    }else if(provider==='codex'){
      args=['app-server','--disable','shell_tool','--disable','unified_exec','-c','web_search="disabled"',
        ...await readOnlyCodexArgs(cmd,prefix,cwd,signal)];
    }
    signal.throwIfAborted();
    const child=this.child=spawn(cmd,[...prefix,...args],{cwd,windowsHide:true,stdio:'pipe',env:{...process.env,OLLACODE_DUO_CHILD:'1'}});
    let diagnostic='';
    child.stderr.on('data',d=>{diagnostic=(diagnostic+d).slice(-500);});
    const fail=e=>{if(this.child===child)this.close(e);};
    child.on('error',fail);
    child.stdin.on('error',fail);
    child.on('close',()=>fail(Error('세션 종료 · '+clean(mask(diagnostic)))));
    createInterface({input:child.stdout,crlfDelay:Infinity}).on('line',line=>{
      if(this.child!==child)return;
      try{this.event(JSON.parse(line));}catch(e){fail(e);}
    });
    if(provider==='codex')this.send({id:1,method:'initialize',params:{clientInfo:{name:'ollacode',version:'2'}}});
    else this.dispatch();
  }
  send(data){this.child.stdin.write(JSON.stringify(data)+'\n');}
  dispatch(){
    const text=this.pending.text;
    if(this.provider==='claude')this.send({type:'user',message:{role:'user',content:text}});
    else if(this.provider==='antigravity')this.send({event:'user',message:{content:text}});
    else this.send({id:++this.seq,method:'turn/start',params:{threadId:this.thread,effort:this.effort,input:[{type:'text',text}]}});
  }
  event(e){
    const t=this.pending,p=e.params;
    if(!t)return;
    const emit=s=>{if(typeof s==='string'&&s){t.out+=s;t.print(clean(s));}};
    const snapshot=s=>{if(typeof s==='string'&&s.startsWith(t.out))emit(s.slice(t.out.length));};
    const finish=(text,usage)=>{
      snapshot(text);
      if(!t.out.trim())throw Error('빈 응답');
      this.pending=null;
      t.resolve({text:t.out,usage});
    };
    if(this.provider==='codex'){
      if(e.error)throw Error(e.error.message);
      if(e.method&&e.id!=null)return this.send({id:e.id,error:{code:-32601,message:'No tools'}});
      if(e.id===1){
        this.send({method:'initialized'});
        this.send({id:2,method:'thread/start',params:{ephemeral:true,model:this.model,sandbox:'read-only',approvalPolicy:'never'}});
      }else if(e.id===2){this.thread=e.result.thread.id;this.seq=2;this.dispatch();}
      else if(e.method==='item/agentMessage/delta')emit(p.delta);
      else if(e.method==='item/completed'&&p.item.type==='agentMessage')snapshot(p.item.text);
      else if(e.method==='thread/tokenUsage/updated'){
        const u=p.tokenUsage.last;
        t.usage={input_tokens:u.inputTokens,output_tokens:u.outputTokens,cached_input_tokens:u.cachedInputTokens};
      }else if(e.method==='turn/completed'){
        if(p.turn.status!=='completed')throw Error(p.turn.error?.message||p.turn.status);
        finish(null,t.usage);
      }
    }else if(this.provider==='claude'){
      if(e.type==='stream_event'&&e.event?.delta?.type==='text_delta')emit(e.event.delta.text);
      if(e.type==='result'){
        if(e.is_error)throw Error(e.result||e.subtype);
        finish(e.result,e.usage);
      }
    }else{
      const update=e.step_update;
      if(update&&!/think|reason|tool/i.test(update.step_type))emit(update.text_delta);
      if(e.event==='result'){
        if(e.result.status!=='SUCCESS')throw Error(e.result.error||e.result.status);
        finish(e.result.response,e.result.usage);
      }
    }
  }
  async ask(input,print,abort){
    permit(this.provider,'model');
    if(this.pending)throw Error('이미 응답 중');
    const text=mask(input),signal=AbortSignal.any([AbortSignal.timeout(180000),...(abort?[abort]:[])]);
    signal.throwIfAborted();
    const release=reserve(text);
    const cancel=()=>this.close(signal.reason);
    signal.addEventListener('abort',cancel,{once:true});
    try{
      const result=await new Promise((resolve,reject)=>{
        this.pending={text,print,resolve,reject,out:''};
        if(this.child)this.dispatch();
        else this.open(signal).catch(e=>this.close(e));
      });
      this.lastUsage=result.usage??{};
      meter(this.provider,this.model,result.usage);
      return result.text;
    }catch(e){this.close();throw e;}
    finally{signal.removeEventListener('abort',cancel);release();}
  }
  close(e=Error('세션 종료')){
    const c=this.child;this.child=null;
    this.pending?.reject(e);this.pending=null;
    if(c){c.stdin.end();c.kill();}
  }
}
