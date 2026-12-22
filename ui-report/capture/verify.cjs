// node verify.cjs <capture folder containing full,narrow,error.json and @xterm/headless>
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const dir=path.resolve(process.argv[2]||'.');
const {Terminal}=require(require.resolve('@xterm/headless',{paths:[dir,__dirname]}));

async function verify(name){
  const {cols,rows,marks,data}=JSON.parse(fs.readFileSync(path.join(dir,name+'.json'),'utf8'));
  const t=new Terminal({cols,rows,allowProposedApi:true,convertEol:true});
  const screens=new Map();
  let offset=0;
  for(const m of marks){
    await new Promise(done=>t.write(data.slice(offset,m.offset),done));
    offset=m.offset;
    const lines=Array.from({length:rows},(_,i)=>t.buffer.active.getLine(i));
    const text=lines.map(l=>l.translateToString(true)).join('\n').trimEnd();
    screens.set(m.name,text);
    if(['08b-full-diff','10-changes'].includes(m.name)){
      assert.match(text,/src[\\/]calc\.js\s+\+4 −1 · 파일 1\/1 · 줄 1–6\/6/);
      assert.doesNotMatch(text,/\[(CRLF|LF)\]|diff --git/);
      for(const [symbol,color] of [['+',2],['-',1]]){
        const line=lines.find(l=>l.translateToString(true).trim().startsWith('2 '+symbol+' export'));
        assert.equal(line?.getCell(5).getFgColor(),color,'diff color '+symbol);
      }
    }
  }
  t.dispose();
  if(name==='error'){
    assert.match(screens.get('e2-error'),/\/retry 재시도 · \/status 연결 확인/);
    assert.doesNotMatch(screens.get('e2-error'),/\/diff 변경 확인/);
    assert.match(screens.get('e3-status'),/권한 모드/);
  }else{
    const start=screens.get('01-start');
    assert.equal(start.match(/Ollacode/g)?.length,1);
    assert.match(start,/Codex[\s\S]*Antigravity/);
    assert.equal(start.match(/› /g)?.length,3);
    assert.match(screens.get('02-slash-menu'),/❯ \/model[\s\S]*\/help/);
    assert.match(screens.get('07-working'),/매번 확인[\s\S]*Esc 중단/);
    assert.doesNotMatch(screens.get('07-working'),/\bask\b/);
    assert.match(screens.get('08-approval'),/y  예[\s\S]*a  이번 세션[\s\S]*n  거절[\s\S]*d  전체/);
    assert.match(screens.get('09-after-edit'),/ divide 에[\s\S]*│ js[\s\S]*│ divide/);
    assert.ok(screens.has('10-changes'));
    if(name==='full')assert.ok(screens.has('08b-full-diff'));
  }
  fs.writeFileSync(path.join(dir,name+'.txt'),[...screens].map(([k,v])=>'## '+k+'\n'+v).join('\n'));
  console.log('PASS',name,cols+'x'+rows,marks.length,'frames');
}
(async()=>{for(const name of ['full','narrow','error'])await verify(name);})().catch(e=>{console.error(e);process.exitCode=1;});
