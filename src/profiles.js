import fs from 'node:fs';
import path from 'node:path';
import {storage} from './trust.js';
import {budget} from './usage.js';
import {workerModels} from './config.js';
const roles=['claude','codex','antigravity'];
export function profile(cwd,config,action='show'){
  const file=storage(cwd,'profiles')+'.json';
  if(action==='save'){
    fs.mkdirSync(path.dirname(file),{recursive:true,mode:0o700});
    const settings={models:workerModels(config),roles:config.teamRoles||{},budget:budget(),windows:config.modelWindows||{}};
    fs.writeFileSync(file,JSON.stringify(settings),{mode:0o600});
  }
  if(!fs.existsSync(file))return '프로젝트 설정 없음 · /profile save';
  const settings=JSON.parse(fs.readFileSync(file,'utf8'));
  if(action==='load'){
    if(!roles.every(p=>!settings.models[p]||typeof settings.models[p]==='string'||typeof settings.models[p].model==='string'))throw Error('모델 설정 오류');
    budget(settings.budget);
    config.providerModels??={};config.providerEfforts??={};
    for(const p of roles){
      const item=settings.models[p];
      config.providerModels[p]=typeof item==='string'?item:item?.model;
      config.providerEfforts[p]=item?.effort;
    }
    config.teamRoles=settings.roles;
    config.modelWindows=settings.windows;
  }
  return JSON.stringify(settings,null,2);
}
export function role(config,arg=''){
  const [,name,instruction]=arg.match(/^(claude|codex|antigravity)\s+(.{1,500})$/)||[];
  if(!name)throw Error('/role claude|codex|antigravity 역할 설명');
  (config.teamRoles??={})[name]=instruction==='off'?'':instruction;
  return name+' · '+(config.teamRoles[name]||'기본 역할');
}
export function windowSize(agent,value){
  const id=agent.model;
  const windows=agent.config.modelWindows??={};
  if(value==='default')delete windows[id];
  else if(value){
    if(!/^\d+$/.test(value)||+value<2048||+value>2000000)throw Error('/window 2048~2000000 | default');
    windows[id]=+value;
  }
  return id+' · 예상 문맥 '+agent.estimateTokens()+' / '+agent.numCtx+' · Ollacode 내부 압축 기준';
}
