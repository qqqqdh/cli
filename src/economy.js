import {estimatedTokens} from './context.js';

// Keep the active turn intact, including any tool confirmations and results.
export function compactTools(messages, max=800) {
  const boundary=messages.findLastIndex(m=>m.role==='user');
  return messages.map((m,i)=>{
    if(i>=boundary||m.role!=='tool'||typeof m.content!=='string'||m.content.length<=max||
      /error|denied|failed|오류|실패/i.test(m.content))return m;
    const n=Math.floor(max/2);
    return {...m,content:m.content.slice(0,n)+'\n[earlier result shortened; read file again for exact content]\n'+m.content.slice(-n)};
  });
}
export function savings(messages,compact){
  return Math.max(0,estimatedTokens(messages)-estimatedTokens(compact));
}
export function costs(tasks,prices={}){
  const groups=new Map();
  for(const t of tasks)for(const c of t.calls){
    const key=[c.provider,c.model].filter(Boolean).join('/');
    const row=groups.get(key)??{n:0,input:0,output:0,usd:0,unknown:0};
    groups.set(key,row);
    row.n++;row.input+=c.input??0;row.output+=c.output??0;
    const rate=Object.hasOwn(prices,key)?prices[key]:prices[c.provider];
    if(!rate||![rate.input,rate.output,c.input,c.output].every(x=>Number.isFinite(x)&&x>=0)){row.unknown++;continue;}
    const cached=Number.isFinite(rate.cached)&&rate.cached>=0&&c.cached>=0&&c.cached<=c.input?c.cached:0;
    row.usd+=((c.input-cached)*rate.input+cached*(rate.cached??0)+c.output*rate.output)/1e6;
  }
  return [...groups].map(([key,r])=>key+' ×'+r.n+' · 입력 '+r.input+' · 출력 '+r.output+' · '+
    (r.unknown===r.n?'금액 미산정':'약 $'+r.usd.toFixed(6))+(r.unknown?' · 제외 '+r.unknown+'건':'')).join('\n')+
    '\n사용자 설정 USD/100만 토큰 기준 추정 · 구독료와 실제 청구 금액은 다를 수 있습니다.';
}
