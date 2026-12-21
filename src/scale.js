import {FileIndex} from './files.js';
export function inspectProject(root){
  const index=new FileIndex(root);
  const t=performance.now();
  const items=index.list();
  const files=items.filter(f=>!f.endsWith('/'));
  const counts=new Map();
  for(const file of files){
    const ext=file.split('.').at(-1).toLowerCase();
    if(ext.length<10)counts.set(ext,(counts.get(ext)||0)+1);
  }
  const extensions=Object.fromEntries([...counts].sort((a,b)=>b[1]-a[1]).slice(0,10));
  return {files:files.length,directories:items.length-files.length,truncated:index.truncated,ms:Math.round(performance.now()-t),extensions};
}
