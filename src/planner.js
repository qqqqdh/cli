import {stripVTControlCharacters as clean} from 'node:util';
export const workers=['claude','codex','antigravity'];
export async function planTeam(goal,cwd,run,signal,models) {
  if(!goal.trim())throw Error('/team auto 목표');
  const {text}=await run('claude',{cwd,signal,model:models.claude,access:'read',
    prompt:'Inspect this repository without edits. Split the goal into exactly three independently editable tasks, one per worker (claude, codex, antigravity), each producing actual file changes in distinct files. Include paths, shared API signatures and acceptance tests. Each worktree starts at HEAD. Only predecessor reports, not their files, are shared. Prefer parallel tasks; list dependencies only when needed. Return only JSON {"claude":{"task":"...","after":[]},"codex":{"task":"...","after":[]},"antigravity":{"task":"...","after":["codex"]}}. Goal: '+goal});
  const plan=JSON.parse(clean(text).trim().replace(/^```(?:json)?\s*|\s*```$/gi,''));
  for(const name of workers){
    const task=plan?.[name];
    if(typeof task?.task!=='string'||!task.task.trim()||task.task.length>4000||
       !Array.isArray(task.after)||task.after.some(dep=>!workers.includes(dep)))
      throw Error('분담 형식 오류 · '+name);
    task.task=task.task.trim();
    task.after=[...new Set(task.after)];
  }
  waves(plan);
  return plan;
}
export function waves(plan) {
  const pending=new Set(workers), batches=[];
  while(pending.size){
    const next=[...pending].filter(w=>plan[w].after.every(d=>!pending.has(d)));
    if(!next.length)throw Error('순환 의존성 · 작업 분담을 다시 생성하세요.');
    batches.push(next);
    next.forEach(w=>pending.delete(w));
  }
  return batches;
}
export async function executePlan(plan,work){
  const pending=new Map();
  for(const group of waves(plan)) for(const name of group){
    const deps=plan[name].after;
    const job=Promise.all(deps.map(d=>pending.get(d))).then(()=>work(name,workers.indexOf(name)));
    pending.set(name,job);
  }
  return Promise.allSettled(waves(plan).flat().map(name=>pending.get(name)));
}
