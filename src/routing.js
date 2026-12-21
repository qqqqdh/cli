export function route(goal, localModel) {
  if(!goal?.trim()) throw Error('/auto 요청');
  if(/설계|아키텍처|architecture|design|마이그레이션/i.test(goal) || goal.length>1800)
    return {provider:'claude',reason:'설계 또는 긴 요구사항'};
  if(/테스트|검증|예외|test|coverage|edge case/i.test(goal))
    return {provider:'antigravity',reason:'테스트 및 검증'};
  if(localModel && goal.length<180 && /설명|요약|summari[sz]e|explain/i.test(goal))
    return {provider:'ollama',model:localModel,reason:'짧은 설명 · 로컬 모델'};
  return {provider:'codex',reason:'구현과 디버깅'};
}

export function uniqueResults(messages) {
  const seen=new Map();
  return messages.map((m,i)=>{
    if(m.role!=='tool'|| typeof m.content!=='string'||m.content.length<512)return m;
    const key=m.tool_name+'\0'+m.content;
    if(!seen.has(key)){ seen.set(key,i);return m; }
    return {...m,content:'[Identical to '+m.tool_name+' result '+(i-seen.get(key))+' messages earlier]'};
  });
}
