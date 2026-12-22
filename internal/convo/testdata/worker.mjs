// Runs calls against the JavaScript modules. stdin: [[name, ...args], ...], stdout: results.
import path from 'node:path';
import {pathToFileURL} from 'node:url';
const src=process.argv[2],load=n=>import(pathToFileURL(path.join(src,n+'.js')).href);
const [context,economy,routing,calls,{Pending},{Agent},{DEFAULT_CONFIG},ollama]=await Promise.all(
  ['context','economy','routing','toolCalls','pending','agent','config','ollama'].map(load));
const api={
  json:list=>list.map(t=>JSON.stringify(JSON.parse(t))),
  excerpt:list=>list.map(([t,n])=>context.excerpt(t,n)),
  diagnostics:list=>list.map(([s,t,n])=>context.keepDiagnostics(s,t,n)),
  history:list=>list.map(({messages:m,point,numCtx,tools})=>{
    const wire=context.contextMessages(m,point),size=context.estimatedTokens(wire,tools),unique=routing.uniqueResults(wire),small=economy.compactTools(unique);
    return {wire,size,boundary:context.historyBoundary(m,point,size,numCtx),notes:context.historyNotes(m,point,m.length,numCtx),unique,small,saved:economy.savings(wire,small)};
  }),
  calls:(list,schemas)=>{
    const handlers=new Map(Object.entries(schemas).map(([k,h])=>[k,{kind:h.kind,tool:{parameters:h.parameters}}]));
    return list.map(raw=>{const {call,error}=calls.parseToolCall(raw);return [call,error??'',calls.toolInputError(call.function.name,call.function.arguments,handlers,{resolve:n=>n==='srv/tool'})??''];});
  },
  pending:list=>list.map(steps=>{const p=new Pending();return steps.map(([op,arg])=>{
    let out=null;
    try{
      if(op==='push')p.items.push(arg);else if(op==='front')p.items.unshift(arg);else if(op==='take')out=p.take()??null;else if(op==='stop')p.stop(arg);
      else{const [,action,n,text]=arg.match(/^(\S+)(?:\s+(\d+))?(?:\s+([\s\S]*))?$/)??[];p.change(action,Number(n)-1,text);}
    }catch(e){out=e.message;}
    return [out,[...p.items],p.paused];
  });}),
  agent:async(host,list)=>{const out=[];for(const c of list){
    const agent=new Agent({config:{...DEFAULT_CONFIG,numCtx:c.numCtx,maxToolResultChars:c.threshold,economy:c.economy,showStats:false,ollamaHost:host+'/js/'+out.length},cwd:process.cwd(),
      skills:{list:()=>[],suggest:()=>[]},mcp:{directTools:()=>[],relevantTo:()=>[]}});
    agent.messages=c.messages;agent.checkpoint=c.point;
    const wire=await agent.prepareContext(c.tools,new AbortController().signal);
    let compact=null;
    if(c.focus)compact=await agent.compact(new AbortController().signal,c.focus);
    out.push({wire,messages:agent.messages,point:agent.checkpoint,saved:agent.lastSavings,compact,input:agent.stats.input,output:agent.stats.output});
  }return out;},
  chat:async(host,n,request)=>{const out=[];for(let i=0;i<n;i++){
    const chunks=[];let error=null;
    try{for await(const c of ollama.chatStream({host:host+'/js/'+i,...request}))chunks.push(c);}
    catch(e){error=[e.message.replace('/js/','/go/'),e.status??0,e.body??''];}
    out.push([chunks,error]);
  }return out;},
  models:async host=>[await ollama.listModels(host),await ollama.modelCapabilities(host,'m'),await ollama.modelCapabilities(host,'none')],
};
let input='';for await(const part of process.stdin.setEncoding('utf8'))input+=part;
const out=[];
for(const [name,...args] of JSON.parse(input))out.push(await api[name](...args)??null);
process.stdout.write(JSON.stringify(out));
