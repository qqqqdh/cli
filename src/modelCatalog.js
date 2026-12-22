import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import {execFile} from 'node:child_process';
import {stripVTControlCharacters as clean} from 'node:util';
import {CONFIG_DIR} from './config.js';
import {executable} from './providers.js';

const levels = ['none','minimal','low','medium','high','xhigh','max','ultra','persistent'];
const labels = ['없음','최소','낮음','보통','높음','매우 높음','최대','울트라','지속'];
const valid = id => typeof id === 'string' && /^[a-zA-Z0-9][\w./:[\]-]*$/.test(id);
const cache = new Map();

async function query(provider, args, input) {
  const [cmd,...prefix] = executable(provider);
  const cwd = path.join(CONFIG_DIR,'provider-workspaces',provider);
  await fs.mkdir(cwd,{recursive:true,mode:0o700});
  return new Promise((resolve,reject)=>{
    const child = execFile(cmd,[...prefix,...args],{cwd,timeout:15000,windowsHide:true,maxBuffer:4*1024*1024},
      (error,out)=>error ? reject(error) : resolve(clean(out)));
    child.stdin?.on('error',()=>{});
    child.stdin?.end(input);
  });
}

export function parseCatalog(provider, data) {
  if (provider === 'codex') {
    return data.models.filter(m=>m.visibility!=='hide' && valid(m.slug)).map(m=>({
      model:m.slug, ...(m.description?{description:clean(m.description)}:{}), label:m.display_name||m.slug, efforts:(m.supported_reasoning_levels||[]).map(e=>e.effort)
    }));
  }
  if (provider === 'claude') {
    const models = data.split(/\r?\n/).flatMap(line=>{
      try { return JSON.parse(line).response?.response?.models ?? []; } catch { return []; }
    });
    return models.filter(m=>valid(m.value) && m.value!=='default').map(m=>({
      model:m.value, ...(m.description?{description:clean(m.description)}:{}), label:m.displayName||m.value, efforts:m.supportedEffortLevels??[]
    }));
  }
  const groups = new Map();
  for (const line of data.split(/\r?\n/)) {
    const [id,title] = line.trim().split(/\t+/);
    if (!valid(id)||!title) continue;
    const suffix = id.split('-').at(-1);
    const effort = levels.includes(suffix) && title.toLowerCase().endsWith('('+suffix+')') ? suffix : null;
    const key = effort ? id.slice(0,-effort.length-1) : id;
    if (!groups.has(key)) groups.set(key,{model:id,label:effort?title.slice(0,-effort.length-2).trim():title,description:title.startsWith('Orchestrator')?'작업 분담':'Antigravity · '+key,efforts:[],variants:{}});
    const group = groups.get(key);
    if (effort) {
      group.variants[effort]=id;
      group.efforts.push(effort);
    }
  }
  return [...groups.values()];
}

export async function catalog(provider) {
  const hit = cache.get(provider);
  if (hit && Date.now()-hit.time<300000) return hit.items;
  let data;
  if (provider==='codex') {
    const root = process.env.CODEX_HOME || path.join(os.homedir(),'.codex');
    data = JSON.parse(await fs.readFile(path.join(root,'models_cache.json'),'utf8'));
  } else if (provider==='claude') {
    const init = {type:'control_request',request_id:'models',request:{subtype:'initialize'}};
    data = await query(provider,['-p','--input-format','stream-json','--output-format','stream-json','--verbose',
      '--tools','','--strict-mcp-config','--no-session-persistence'],JSON.stringify(init)+'\n');
  } else data = await query(provider,['models']);
  const items = parseCatalog(provider,data);
  if (!items.length) throw Error('모델 목록 없음');
  cache.set(provider,{items,time:Date.now()});
  return items;
}

export async function chooseModel(editor, provider, current, effort, load=catalog, quick) {
  let models, failed=false;
  try { models=await load(provider); }
  catch { models=[]; failed=true; }
  const rows=[{label:'CLI 기본 모델',efforts:[]},...models];
  const matches=m=>m.model===current || Object.values(m.variants??{}).includes(current);
  if (current && !rows.some(matches)) rows.push({label:current,model:current,efforts:effort?[effort]:[]});
  const initial=Math.max(0,rows.findIndex(matches));
  if(quick && (!current||!initial||!rows[initial].efforts.length||failed))throw Error('지원하는 세부 모델을 /model 에서 먼저 선택하세요.');
  const i=quick?initial:await editor.select(provider+' · 세부 모델'+(failed?' · 목록 조회 실패, CLI 로그인 확인':''),
    rows.map((m,j)=>({label:m.label,hint:[j===initial?'(현재)':'',m.description||(m.efforts.length?'추론 설정 가능':m.model?'추론 기본값':'')].filter(Boolean).join(' · ')})),{initial});
  if (i<0) return;
  const row=rows[i];
  const available=levels.filter(level=>row.efforts.includes(level));
  if (!available.length) return {model:row.model};
  const variants=row.variants;
  const options=variants ? available : [undefined,...available];
  const selected=variants ? available.find(e=>variants[e]===(matches(row)?current:row.model)) : (matches(row)?effort:undefined);
  const index=Math.max(0,options.indexOf(selected));
  if(quick && quick!=='pick'){
    const level=quick==='default'?undefined:quick;
    if(!options.includes(level)) throw Error('지원 단계 · '+options.map(e=>e||'default').join(' / '));
    return {model:variants?variants[level]:row.model,effort:level};
  }
  const j=await editor.select(row.label+' · 추론 수준',options.map(e=>({
    label:e ? labels[levels.indexOf(e)]+' ('+e+')' : 'CLI 기본값',
    hint:e && variants ? variants[e] : ''
  })),{initial:index});
  if(j<0)return;
  const value=options[j];
  return {model:variants ? variants[value] : row.model,effort:value};
}
