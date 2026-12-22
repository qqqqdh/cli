// Standalone, offline study. No terminal history, paths, user identifiers or uploads.
import {createInterface} from 'node:readline/promises';
import fs from 'node:fs';
import {randomUUID} from 'node:crypto';

export const scenarios=[
  '빈 테스트 폴더에서 시작하고 모델과 추론 수준을 바꾼 뒤 현재 값을 읽으세요.',
  '한글을 조합하고 여러 줄을 붙여 넣으세요. 창을 줄였다 키우고 초안을 확인하세요.',
  '긴 응답 도중 휠로 이전 내용을 읽고 입력 중인 문장으로 돌아오세요.',
  '두 요청을 예약하고 실행을 멈춘 뒤 두 번째 요청만 앞으로 옮기세요.',
  '대화에서 특정 답변을 찾아 복사하고 도구 기록을 펼쳤다 닫으세요.',
  '일회용 파일 두 개를 편집하고 한 줄을 수정 요청으로 만든 뒤 한 파일만 복원하세요.',
  '팀 작업 화면에서 각 모델의 상태를 보고 작업별 사용량을 확인하세요.'
];
export function summarize(rows){
  if(rows.length!==scenarios.length||rows.some(r=>!Number.isInteger(r.ease)||r.ease<1||r.ease>5||!['y','n','s'].includes(r.result)))throw Error('응답 형식 확인');
  const done=rows.filter(r=>r.result!=='s');
  return {attempts:done.length,success:done.filter(r=>r.result==='y').length,skipped:rows.length-done.length,
    ease:done.length?done.reduce((s,r)=>s+r.ease,0)/done.length:null};
}
export async function study(){
  const rl=createInterface({input:process.stdin,output:process.stdout});
  const rows=[];
  try{
    console.log('별도 터미널에서 일회용 프로젝트를 사용하세요. 모델 호출에는 비용이 생길 수 있습니다. 응답은 현재 폴더에만 저장합니다.');
    const terminal=await rl.question('환경 번호 1 Windows Terminal / 2 CMD / 3 PowerShell / 4 VS Code / 5 기타 › ');
    if(!/^[1-5]$/.test(terminal))throw Error('환경 번호 확인');
    for(const task of scenarios){
      await rl.question(task+'  Enter 시작');
      const start=Date.now();
      let answer;
      do{answer=await rl.question('성공 y / 실패 n / 건너뜀 s 와 편의성 1~5 (예 y4, s1) › ')}while(!/^[yns][1-5]$/.test(answer));
      rows.push({task,result:answer[0],ease:Number(answer[1]),ms:Date.now()-start});
    }
    const result={version:JSON.parse(fs.readFileSync(new URL('../package.json',import.meta.url))).version,terminal,rows,summary:summarize(rows)};
    const file='study-'+randomUUID()+'.json';
    fs.writeFileSync(file,JSON.stringify(result,null,2),{flag:'wx',mode:0o600});
    console.log(file,result.summary);
  }finally{rl.close()}
}
