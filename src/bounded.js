import fs from 'node:fs/promises';
export async function readText(file){
  const fd=await fs.open(file,'r');
  try{
    const stat=await fd.stat();
    if(!stat.isFile()||stat.nlink!==1||stat.size>4194304)throw Error('4 MiB 이하 일반 텍스트 파일만 허용됩니다.');
    const buf=Buffer.alloc(stat.size+1);
    const {bytesRead}=await fd.read(buf,0,buf.length,0);
    if(bytesRead!==stat.size||buf.subarray(0,bytesRead).includes(0))throw Error('바이너리 또는 변경 중인 파일');
    return new TextDecoder('utf8',{fatal:true,ignoreBOM:true}).decode(buf.subarray(0,bytesRead));
  }finally{await fd.close();}
}
