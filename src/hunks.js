export function splitHunks(part){
  if(!/^diff --git /u.test(part)||/^(new file|deleted file|rename |copy |old mode|new mode|GIT binary)/m.test(part))return;
  const [header,...chunks]=part.split(/(?=^@@ -\d)/m);
  if(chunks.length<2||!header.includes('\n--- a/')||!header.includes('\n+++ b/'))return;
  return {header,chunks};
}
// Only original ordered subsequences may be applied. No user-edited patch bytes.
export function approvedSubset(diff,chosen){
  if(!chosen)return false;
  const original=diff.split(/(?=^diff --git )/m);
  let cursor=0;
  for(const part of chosen.split(/(?=^diff --git )/m)){
    while(cursor<original.length&&original[cursor].split('\n',1)[0]!==part.split('\n',1)[0])cursor++;
    const full=original[cursor++];
    if(!full)return false;
    if(full===part)continue;
    const h=splitHunks(full);
    if(!h||!part.startsWith(h.header))return false;
    const selection=part.slice(h.header.length).split(/(?=^@@ -\d)/m);
    let i=0;
    for(const c of selection){
      i=h.chunks.indexOf(c,i);
      if(i===-1)return false;
      i++;
    }
  }
  return true;
}
export async function chooseHunks(editor,part,view){
  const {header,chunks}=splitHunks(part);
  const keep=[];
  for(const [i,c] of chunks.entries()){
    await view(editor,header+c,'변경 구간 '+(i+1)+'/'+chunks.length);
    const pick=await editor.select('이 구간을 포함할까요?',[{label:'제외'},{label:'포함'}]);
    if(pick<0)return;
    if(pick)keep.push(c);
  }
  return keep.length?header+keep.join(''):'';
}
