import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {PassThrough} from 'node:stream';
import {builtinTools} from '../src/tools.js';
import {renderDiff} from '../src/diff.js';
import {Editor} from '../src/editor.js';
import {commandGuide,compactPath,quickMenu,retryHint,wrapWords} from '../src/guide.js';
import {padEnd,strWidth,stripAnsi} from '../src/ui.js';
import {MarkdownStream} from '../src/markdown.js';
import {fullDiff} from '../src/reviewPanel.js';

test('UI-03 actual edit preserves LF, CRLF, mixed neighbours and undo input',async t=>{
  const cwd=fs.mkdtempSync(path.join(os.tmpdir(),'olla-eol-'));
  t.after(()=>fs.rmSync(cwd,{recursive:true,force:true}));
  const f=path.join(cwd,'calc.js'),tool=builtinTools.find(x=>x.name==='edit_file');
  for(const eol of ['\r\n','\n']){
    const src='위'+eol+'값'+eol+'끝';
    fs.writeFileSync(f,src);
    const args={path:'calc.js',old_string:'위\n값',new_string:'위\n새 값\r\n추가'};
    const plan=await tool.plan(args,{cwd});
    await tool.run(args,{cwd,beforeWrite:(_,before)=>assert.equal(before,src)});
    assert.equal(fs.readFileSync(f,'utf8'),['위','새 값','추가','끝'].join(eol));
    assert.equal(plan.after,fs.readFileSync(f,'utf8'));
    assert.doesNotMatch(renderDiff(src,plan.after).fullLines.join('\n'),/\[(CRLF|LF)\]/);
  }
  fs.writeFileSync(f,'a\r\na\n');
  const args={path:'calc.js',old_string:'a',new_string:'b\nc'};
  await assert.rejects(tool.plan(args,{cwd}),/matches 2/);
  await tool.run({...args,replace_all:true},{cwd});
  assert.equal(fs.readFileSync(f,'utf8'),'b\r\nc\r\nb\nc\n');
  const d=renderDiff('a\r\nb\r\n','a\nc\n');
  assert.equal(d.eolSummary,'줄바꿈 CRLF→LF 1줄');
  assert.equal(d.fullLines.filter(l=>l.includes('[')).length,2);
});

test('UI-04 guide lists each command once, supports detailed topics and eight shortcuts',()=>{
  const quickCommands=quickMenu.map(item=>item.name);
  assert.equal(new Set(quickCommands).size,8);
  const commands=Object.fromEntries([...quickCommands,'other','accounts'].map(n=>[n,{desc:'설명 · 상세'}]));
  const rows=commandGuide(commands,60);
  assert.equal(rows.filter(l=>l.startsWith('[ ')).length,5);
  assert.equal(rows.filter(l=>l.startsWith('/')).length,Object.keys(commands).length);
  assert.match(commandGuide(commands,40,'team').join('\n'),/\/team apply/);
  assert.match(commandGuide(commands,40,'toString')[0],/찾을 수/);
});

test('UI-05/06 Korean columns and word wrapping respect terminal width',()=>{
  for(const value of ['권한 모드','컨텍스트','MCP'])assert.equal(strWidth(padEnd(value,10)),10);
  const file='C:\\프로젝트\\긴 경로\\자료\\테스트.js';
  const short=compactPath(file,22);
  assert.ok(strWidth(short)<=22 && short.includes('…') && short.endsWith('테스트.js'));
  const rows=wrapWords('연결 오류가 발생했습니다. 다음 명령으로 확인하세요.',20);
  assert.ok(rows.every(l=>strWidth(l)<=20));
  assert.equal(rows.join(' ').replace(/\s+/g,' '),'연결 오류가 발생했습니다. 다음 명령으로 확인하세요.');
  assert.match(retryHint(Error('fetch failed')),/status/);
  assert.match(retryHint(Error('401')),/accounts/);
});

test('UI-02/08 approval shortcuts only apply to confirmation and full view labels files',async t=>{
  const input=new PassThrough(),output=new PassThrough();
  Object.assign(output,{columns:80,rows:24,isTTY:true,ollacodeScreen:true});
  const editor=new Editor({input,output});
  t.after(()=>{editor.restore();input.destroy();});
  const items=['예','세션','거절','전체'].map(label=>({label}));
  for(const [i,s] of [...'yand1234'].entries()){
    const answer=editor.select('승인',items,{shortcuts:'yand'});
    editor.dispatch('y',{name:'paste'});
    editor.dispatch(s,{name:s});
    assert.equal(await answer,i%4);
  }
  const answer=editor.select('일반',items);
  editor.dispatch('a',{name:'a'});editor.dispatch('',{name:'escape'});
  assert.equal(await answer,-1);
  const panel=fullDiff(editor,[{name:'src/calc.js',stats:'  +1 −1',lines:['   1 - old','   1 + new']}]);
  assert.match(stripAnsi(output.read().toString()),/src\/calc.js  \+1 −1 · 파일 1\/1 · 줄 1–2\/2/);
  editor.dispatch('',{name:'escape'});await panel;
});

test('UI-10 inline code spacing and consistent code gutter',()=>{
  const md=new MarkdownStream(),tick=String.fromCharCode(96);
  assert.equal(stripAnsi(md.format('이'+tick+'code'+tick+'는')),'이 code 는');
  for(const line of [tick.repeat(3)+'js','x()',tick.repeat(3)])assert.ok(stripAnsi(md.format(line)).startsWith('│'));
});
