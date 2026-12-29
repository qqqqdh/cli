// Only JS API calls and callbacks run here. Go owns the fixtures, decisions and filesystem.
import path from 'node:path';
import {pathToFileURL} from 'node:url';
import {createInterface} from 'node:readline';
const lines=createInterface({input:process.stdin})[Symbol.asyncIterator]();
const send=value=>new Promise(resolve=>real(JSON.stringify(value)+'\n',resolve));

const root=process.argv[2],cwd=path.join(process.cwd(),'case');
const load=n=>import(pathToFileURL(path.join(root,'src',n+'.js')).href);
process.stdout.columns=100;
const real=process.stdout.write.bind(process.stdout);
let agent;
async function invoke({scenario:s,fixture,undo}){
  if(fixture){
    const {cliChat}=await load('providers');
    process.env.FAKE_CASE=JSON.stringify(fixture);
    const r={name:fixture.name,chunks:[]};
    try{
      const signal=fixture.cancel?AbortSignal.timeout(700):undefined;
      for await(const m of cliChat(fixture.provider,{messages:[{role:'user',content:'안녕'}],tools:[{function:{name:'read_file'}}],signal},process.cwd()))r.chunks.push(m);
    }catch(e){r.error=[e.name,e.message];}
    return r;
  }
  if(undo){agent.undo();agent=null;return {};}
  const [{Agent},{DEFAULT_CONFIG},{SkillRegistry},{McpManager},{parseToolCall,toolInputError}]=await Promise.all(['agent','config','skills','mcp','toolCalls'].map(load));
  const confirms=[];
  const config={...structuredClone(DEFAULT_CONFIG),provider:'ollama',permissionMode:s.mode??'ask',mcpServers:{},showStats:false,fast:!!s.fast,restricted:!!s.restricted};
  agent=new Agent({cwd,config,mcp:new McpManager(config),skills:new SkillRegistry({cwd,externalDirs:[]}),mcpServers:[],
    ui:{async confirm(r){confirms.push([r.label,r.preview,r.detail]);await send({confirm:true});return JSON.parse((await lines.next()).value);}}});
  agent.capabilities=['completion','tools'];agent.undoStack.push([]);
  const {handlers}=agent.buildTools();
  if(s.extra){
    handlers.set('mcp__s__t',{name:'mcp__s__t',kind:'mcp',server:'s',tool:{name:'t',description:'',inputSchema:{type:'object'},annotations:{readOnlyHint:true}}});
    handlers.set('load_note',{name:'load_note',kind:'builtin',tool:{description:'',parameters:{type:'object',properties:{}},name:'load_note',run:async()=>'실행 load_note',readOnly:true}});
  }
  let screen='';
  process.stdout.write=(b,...r)=>{screen+=b;r.find(f=>typeof f==='function')?.();return true;};
  const results=[];
  try{for(const [name,args] of s.calls){
    const {call}=parseToolCall({function:{name,arguments:args}}),a=call.function.arguments;
    const invalid=toolInputError(name,a,handlers,agent.mcp);
    results.push(invalid?{invalid}:await agent.executeTool(name,a,handlers,new AbortController().signal));
  }}finally{process.stdout.write=real;}
  return {name:s.name,results,confirms,screen};
}
for await(const line of lines)await send(await invoke(JSON.parse(line)));
process.exit(0);
