import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {createServer} from 'node:http';

test('/model lists local models and all three CLIs across provider switches', async t => {
  const cwd=fs.mkdtempSync(path.join(os.tmpdir(),'olla-picker-'));
  const home=process.env.HOME, profile=process.env.USERPROFILE;
  process.env.HOME=process.env.USERPROFILE=cwd;
  t.after(()=>{
    process.stdin.pause();
    if(home===undefined)delete process.env.HOME;else process.env.HOME=home;
    if(profile===undefined)delete process.env.USERPROFILE;else process.env.USERPROFILE=profile;
    fs.rmSync(cwd,{recursive:true,force:true,maxRetries:3});
  });
  const {startRepl}=await import('../src/repl.js');
  const {Editor}=await import('../src/editor.js');
  const {loadConfig,workerModels}=await import('../src/config.js');
  const {Agent}=await import('../src/agent.js');
  const {SkillRegistry}=await import('../src/skills.js');
  const {McpManager}=await import('../src/mcp.js');
  const config=loadConfig(cwd);
  let locals=['a:1','b:2','c:3'];
  if(process.env.OLLA_PICKER_REAL==='1'){
    const {listModels}=await import('../src/ollama.js');
    locals=(await listModels(config.ollamaHost)).map(m=>m.name);
    assert.ok(locals.length);
  }else{
    const server=createServer((req,res)=>res.end(JSON.stringify(req.url==='/api/tags'
      ? {models:locals.map(name=>({name}))} : {capabilities:['tools']})));
    await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
    t.after(()=>server.close());
    config.ollamaHost='http://127.0.0.1:'+server.address().port;
  }
  Object.assign(config,{warmup:false,provider:'ollama',model:locals.at(-1),providerModels:{claude:'sonnet'}});
  const skills=new SkillRegistry({cwd,externalDirs:[]}),mcp=new McpManager(config);
  const agent=new Agent({config,cwd,mcp,skills});
  const labels=[...locals,'Codex','Claude Code','Antigravity'];
  const picks=[locals.length,locals.length,locals.length,locals.length+1,locals.length+2,...locals.keys(),-1];
  const loadCatalog=async provider=>[{
    label:provider+' detail',model:{codex:'gpt-test',claude:'sonnet',antigravity:'gemini-high'}[provider],
    efforts:['low','high'],...(provider==='antigravity'?{variants:{low:'gemini-low',high:'gemini-high'}}:{})
  }];
  const choices=[1,1,1,-1,1,2,1,1,1,1];
  const effortHistory=[];
  const observed=[],menus=[];
  t.mock.method(Editor.prototype,'select',async (title,items,{initial})=>{
    if(!title.startsWith('모델 선택'))return choices.shift();
    menus.push([items.map(i=>i.label),initial,items[initial].hint]);
    return picks[menus.length-1];
  });
  t.mock.method(Editor.prototype,'readLine',async ()=>{
    observed.push(agent.model); effortHistory.push(agent.effort);
    if(observed.length<=picks.length)return '/model';
  });
  await startRepl({config,agent,cwd,mcp,skills,loadCatalog});
  assert.deepEqual(observed,[locals.at(-1),'codex/gpt-test','codex/gpt-test','codex/gpt-test','claude/sonnet','antigravity/gemini-high',...locals,locals.at(-1)]);
  assert.deepEqual(effortHistory.slice(0,7),[undefined,'low','low','high','low','high',undefined]);
  assert.deepEqual(workerModels(loadConfig(cwd)),{
    codex:{model:'gpt-test',effort:'high'},claude:{model:'sonnet',effort:'low'},
    antigravity:{model:'gemini-high',effort:'high'}
  });
  assert.equal(menus.length,picks.length);
  for(const [i,[names,initial,hint]] of menus.entries()){
    assert.deepEqual(names,labels);
    assert.equal(initial,i?picks[i-1]:locals.length-1);
    assert.match(hint,/현재/);
  }
  console.log('Menu:',labels.join(' | '));
});

test('model catalogs filter unavailable models and bind Antigravity variants to effort',async()=>{
  const {parseCatalog,chooseModel}=await import('../src/modelCatalog.js');
  const codex=parseCatalog('codex',{models:[
    {slug:'hidden',visibility:'hide'},
    {slug:'test-a',visibility:'list',supported_reasoning_levels:[{effort:'high'}]}
  ]});
  assert.deepEqual(codex,[{model:'test-a',label:'test-a',efforts:['high']}]);
  const claude=parseCatalog('claude',JSON.stringify({response:{response:{models:[
    {value:'haiku',displayName:'Haiku'},{value:'opus',supportedEffortLevels:['medium','max']}
  ]}}}));
  assert.deepEqual(claude.map(m=>m.efforts),[[],['medium','max']]);
  const agy=parseCatalog('antigravity','neon-high\tNeon (High)\nneon-low\tNeon (Low)\nplain\tOther');
  assert.equal(agy.length,2);
  const picks=[1,0];
  assert.deepEqual(await chooseModel({select:()=>picks.shift()},'antigravity','neon-high','high',async()=>agy),
    {model:'neon-low',effort:'low'});
  assert.deepEqual(await chooseModel({select:()=>1},'claude',undefined,undefined,async()=>claude),{model:'haiku'});
  assert.equal(await chooseModel({select:()=>-1},'codex',undefined,undefined,async()=>{throw Error('offline')}),undefined);
});

test('reasoning is forwarded to each CLI and omitted for CLI defaults',async()=>{
  const {invocation}=await import('../src/providers.js');
  const {Live}=await import('../src/live.js');
  for(const provider of ['claude','codex','antigravity']){
    const opts={model:'test',access:'model',prompt:'check'};
    const args=invocation(provider,{...opts,effort:'high'}).args;
    assert.equal(args[args.indexOf('--model')+1],'test');
    if(provider==='codex')assert.ok(args.includes('model_reasoning_effort="high"'));
    else assert.equal(args[args.indexOf('--effort')+1],'high');
    assert.doesNotMatch(invocation(provider,opts).args.join(' '),/effort/);
    assert.throws(()=>invocation(provider,{...opts,effort:'invalid'}));
  }
  const live=new Live('codex','test',undefined,'high');
  const sent=[];
  live.send=data=>sent.push(data);
  live.pending={text:'check'};
  live.event({id:1,result:{}});
  live.event({id:2,result:{thread:{id:'thread'}}});
  assert.equal(sent.at(-2).params.model,'test');
  assert.equal(sent.at(-1).params.effort,'high');
});
