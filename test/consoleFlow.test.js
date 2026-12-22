import test from 'node:test';
import assert from 'node:assert/strict';
import {dock,actions} from '../src/consoleFlow.js';
import {approvalKey,safePath} from '../src/permissions.js';
import {MarkdownStream} from '../src/markdown.js';
import {strWidth} from '../src/ui.js';
import {authenticate} from '../src/update.js';
import {createHash} from 'node:crypto';
test('14 dock fits a long Korean project and survives later messages',()=>{
  for(const w of [30,60,80,156]){
    const rows=dock('한글'.repeat(30),{provider:'codex'},w,'일반');
    assert.ok(rows.every(s=>strWidth(s)<=w));
  }
  assert.match(dock('club',{model:'m'},80,'일반')[0],/F1/);
});
test('14 recovery targets only failed worker',()=>{
 const opts=actions('id',{status:'중단',workers:{claude:{error:'offline'},codex:{}}});
 assert.equal(opts.filter(o=>o.value.startsWith('retry')).length,1);
});
test('14 approved arguments, provider and cwd must match',()=>{
 const key=approvalKey('a','b','shell',{command:'x'});
 for(const v of [['d','b','shell',{command:'x'}],['a','b','shell',{command:'y'}],['a','c','shell',{command:'x'}]])assert.notEqual(approvalKey(...v),key);
});
test('14 guard blocks paths and unsigned channel',()=>{
 for(const p of ['../outside','.env','x/id_ed25519','x.pem'])assert.throws(()=>safePath('.',p));
 assert.throws(()=>authenticate(Buffer.from('x'),createHash('sha256').update('x').digest('hex')));
});
test('14 Korean markdown table and literal pipe in code',()=>{
 const m=new MarkdownStream();
 assert.doesNotMatch(m.format('|---|---|'),/\|/);
 assert.match(m.format('| app.js | 동작 |'),/│/);
 m.format('```');assert.match(m.format('|---|---|'),/\|---/);
});

import {approvedSubset,splitHunks} from '../src/hunks.js';
test('15 forbid forged hunk bodies, reordering and duplicate chunks',()=>{
 const file='diff --git a/n b/n\n--- a/n\n+++ b/n\n@@ -1 +1 @@\n-x\n+y\n@@ -13 +13 @@\n-z\n+k\n';
 const {header,chunks:[a,b]}=splitHunks(file);
 assert.ok(approvedSubset(file,header+b));
 for(const invalid of [a+a,b+a,a+'+extra\n'])assert.ok(!approvedSubset(file,header+invalid));
});
