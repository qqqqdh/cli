import {costs} from './economy.js';
import {readJson,USER_CONFIG} from './config.js';
import fs from 'node:fs';
import path from 'node:path';
import { AsyncLocalStorage } from 'node:async_hooks';
import { createHash } from 'node:crypto';
import { CONFIG_DIR } from './config.js';

let limit=0;
export function budget(value) {
  if(value!==undefined){
    const n=value==='off'?0:Number(value);
    if(!Number.isSafeInteger(n)||n<0) throw Error('/budget 양의 정수 | off');
    limit=n;
  }
  return limit;
}
export function reserve(text){
  const t=active.getStore();
  if(!t?.limit)return ()=>{};
  const estimate=Math.ceil(Buffer.byteLength(text)/3)+256;
  const predicted=t.spent+t.pending+estimate;
  if(predicted>t.limit) throw Error('작업 예산 초과 예상 · '+predicted+' / '+t.limit+' · /budget 으로 조정하세요.');
  if(predicted>=t.limit*.8&&!t.warned){
    t.warned=true;
    console.error('작업 토큰 예산 80% 이상 사용 예상 · '+predicted+' / '+t.limit);
  }
  t.pending+=estimate;
  let released=false;
  return ()=>{if(!released){t.pending-=estimate;released=true;}};
}
const active = new AsyncLocalStorage();
const filename = cwd => path.join(CONFIG_DIR, 'usage', createHash('sha256').update(fs.realpathSync(cwd)).digest('hex') + '.jsonl');
export function meter(provider, model, u = {},release=()=>{}) {
  release();
  const task = active.getStore();
  if (!task) return;
  const input = u.input_tokens ?? u.prompt_eval_count;
  task.calls.push({ provider, model, input: input == null ? null :
    input + (provider === 'claude' ? (u.cache_read_input_tokens || 0) + (u.cache_creation_input_tokens || 0) : 0),
    output: u.output_tokens ?? u.eval_count ?? null,
    cached: u.cached_input_tokens ?? u.cache_read_input_tokens ?? u.cache_read_tokens ?? null });
  const last=task.calls.at(-1);
  task.spent+=(last.input??0)+(last.output??0);
  if(task.limit && task.spent>=task.limit) console.error('작업 예산 도달 · 다음 모델 호출을 중지합니다.');
}
export async function track(cwd, kind, run, onRecord) {
  const task = { limit,spent:0,pending:0,start: Date.now(), kind, calls: [], status: '완료' };
  try {
    const result = await active.run(task, run);
    if (result?.stopped) task.status = '중단';
    return result;
  } catch (e) {
    task.status = e.name === 'AbortError' ? '취소' : '오류';
    throw e;
  } finally {
    task.ms = Date.now() - task.start;
    onRecord?.(structuredClone(task));
    try {
      const file = filename(cwd);
      fs.mkdirSync(path.dirname(file), { recursive: true, mode: 0o700 });
      fs.appendFileSync(file, JSON.stringify(task) + '\n', { mode: 0o600 });
    } catch (e) { console.error('사용량 저장 실패', e.message); }
  }
}
export function recentUsage(file,count){
  if(count==='all')return fs.readFileSync(file,'utf8');
  const fd=fs.openSync(file,'r');
  try{
    let pos=fs.fstatSync(fd).size,lines=0;
    const parts=[];
    while(pos>0&&lines<=Number(count)){
      const size=Math.min(65536,pos);pos-=size;
      const buf=Buffer.alloc(size);
      const chunk=buf.subarray(0,fs.readSync(fd,buf,0,size,pos));
      for(const b of chunk)if(b===10)lines++;
      parts.push(chunk);
    }
    const text=Buffer.concat(parts.reverse()).toString('utf8');
    return pos?text.slice(text.indexOf('\n')+1):text;
  }finally{fs.closeSync(fd);}
}
export function usage(cwd, limit = '10') {
  const audit=limit==='audit';
  if(audit)limit='all';
  const byModel=limit==='cost';
  if(byModel)limit='all';
  if (!/^(all|[1-9]\d*)$/.test(limit)) throw Error('/usage [개수|all]');
  const file = filename(cwd);
  if (!fs.existsSync(file)) return '이 프로젝트의 기록이 없습니다.';
  const tasks = recentUsage(file,limit).trim().split('\n').flatMap(line => {
    try { return [JSON.parse(line)]; } catch { return []; }
  }).slice(limit === 'all' ? 0 : -Number(limit));
  const rates=(audit||byModel)?readJson(USER_CONFIG)?.pricesUSD??{}:{};
  if(audit)return tasks.map(t=>{
    const incomplete=t.calls.filter(c=>c.input==null||c.output==null).length;
    const counted=t.calls.reduce((n,c)=>n+(c.input??0)+(c.output??0),0);
    const status=!t.calls.length?'호출 기록 없음':t.spent!==counted?'합계 불일치':incomplete?'측정 누락 '+incomplete+'건':'기록 합계 일치';
    return new Date(t.start).toLocaleString()+' '+t.kind+' · '+t.status+' · '+counted+' 토큰 · '+status+'\n'+costs([t],rates);
  }).join('\n');
  if(byModel)return costs(tasks,rates);
  const total = (calls, key) => calls.some(c => c[key] != null) ?
    calls.reduce((n,c) => n + (c[key] || 0), 0).toLocaleString() + (calls.some(c => c[key] == null) ? '+' : '') : '—';
  const summary = calls => '입력 ' + total(calls,'input') + ' · 출력 ' + total(calls,'output') + ' · 캐시 읽기 ' + total(calls,'cached');
  return tasks.map(t => {
    const groups = Object.groupBy(t.calls, c => [c.provider,c.model].filter(Boolean).join('/'));
    return [new Date(t.start).toLocaleString() + '  ' + t.kind + ' · ' + t.status + ' · ' + (t.ms/1000).toFixed(1) + '초',
      ...Object.entries(groups).map(([key, calls]) => '  ' + key + ' ×' + calls.length + '  ' + summary(calls))].join('\n');
  }).join('\n') + '\n합계 ' + summary(tasks.flatMap(t => t.calls)) + '\n캐시 집계 기준은 CLI별로 다름 · 실패한 호출은 누락될 수 있음 · — 미제공 · + 일부 누락';
}
