import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { PassThrough, Writable } from 'node:stream';
import { test } from 'node:test';
import { Editor } from '../src/editor.js';
import { renderDiff } from '../src/diff.js';
import { expandMentions, fileMentions } from '../src/files.js';

function terminal(t) {
  const input = new PassThrough();
  let screen = '';
  const output = new Writable({ write(chunk, _, done) { screen = chunk.toString(); done(); } });
  output.rows = 7;
  output.columns = 72;
  const editor = new Editor({ input, output });
  t.after(() => { input.destroy(); editor.restore(); });
  return { editor, key: (s) => input.write(s), screen: () => screen };
}

const log = Array.from({ length: 80 }, (_, i) => `오류 ${i + 1}`).join('\n');

test('bracketed paste stays folded, can be inspected, and sends its original text', async (t) => {
  const { editor, key, screen } = terminal(t);
  const result = editor.readLine({ prompt: () => '› ', history: [] });
  key('확인 ');
  key('\x1b[200~' + log.replaceAll('\n', '\r\n') + '\x1b[201~');
  assert.match(screen(), /붙여넣은 로그 · 80줄/);
  assert.doesNotMatch(screen(), /오류 79/);
  key('\x0f');
  key('\x1b[F');
  assert.match(screen(), /오류 80/);
  editor.handler('', { name: 'escape' });
  key(' 부탁');
  key('\r');
  assert.equal(await result, '확인 ' + log + ' 부탁');
});

test('unbracketed log paste can be removed with one Backspace', async (t) => {
  const { editor, key, screen } = terminal(t);
  const result = editor.readLine({ prompt: () => '› ', history: [] });
  key('질문 ');
  key(log);
  assert.match(screen(), /붙여넣은 로그 · 80줄/);
  key('\x7f');
  key('\r');
  assert.equal(await result, '질문 ');
});

test('a log pasted during a response arrives folded at the next prompt with newlines intact', async (t) => {
  const { editor, key, screen } = terminal(t);
  const stop = editor.watch(() => assert.fail('paste interrupted the response'));
  key('\x1b[200~' + log + '\x1b[201~');
  stop();
  const result = editor.readLine({ prompt: () => '› ', history: [] });
  assert.match(screen(), /붙여넣은 로그 · 80줄/);
  key('\r');
  assert.equal(await result, log);
});

test('removes a quoted image mention without disturbing folded text or the rest of a draft', async (t) => {
  const { editor, key } = terminal(t);
  const result = editor.readLine({ prompt: () => '', history: [],
    onAttachments: async (text) => [...fileMentions(text, '.')][1] });
  key('\x1b[200~' + log + '\x1b[201~');
  key(' 🖼 @첫.png @"자료/두 번째.png" 질문');
  key('\x07');
  await new Promise((r) => setImmediate(r));
  key('\r');
  assert.equal(await result, log + ' 🖼 @첫.png  질문');
});

test('approval summary counts physical lines and the full diff includes the omitted tail', () => {
  const diff = renderDiff('', log + '\n', { maxLines: 3 });
  assert.equal(diff.added, 80);
  assert.equal(diff.removed, 0);
  assert.match(diff.lines.at(-1), /줄 더/);
  assert.match(diff.fullLines.at(-1), /오류 80/);
  assert.equal(renderDiff('a\n', '').removed, 1);
});

test('a folded attachment can be listed and removed without changing other text or images', async (t) => {
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), 'ollacode-attachments-'));
  t.after(() => fs.rmSync(cwd, { recursive: true, force: true }));
  const images = ['앞.png', '두 번째.png', '끝.png'];
  for (const name of images) fs.writeFileSync(path.join(cwd, name), '');
  const { editor, key, screen } = terminal(t);
  const listed = [];
  const mentions = (text) => [...fileMentions(text, cwd)].map(entry => entry.ref);
  const result = editor.readLine({
    prompt: () => '', history: [],
    footer: (_display, source) => ['첨부 ' + mentions(source ?? _display).join(', ')],
    onAttachments: async source => {
      listed.push(mentions(source));
      return listed.length === 1 ? undefined : [...fileMentions(source, cwd)][1];
    },
  });
  const pasted = '🖼 로그\n' + log + '\n@"두 번째.png" 설명';
  key('@앞.png ');
  key('\x1b[200~' + pasted + '\x1b[201~');
  key(' @끝.png');
  assert.match(screen(), /첨부 앞.png, 두 번째.png, 끝.png/);
  for (let i = 0; i < 2; i++) {
    key('\x07');
    await new Promise(r => setImmediate(r));
  }
  assert.deepEqual(listed, [images, images]);
  assert.match(screen(), /붙여넣은 로그/);
  assert.match(screen(), /첨부 앞.png, 끝.png/);
  key(' 확인');
  key('\r');
  const sent = await result;
  assert.equal(sent, '@앞.png ' + pasted.replace('@"두 번째.png"', '') + ' @끝.png 확인');
  assert.deepEqual(expandMentions(sent, cwd).images, [images[0], images[2]].map(name => path.join(cwd, name)));
});

test('approval preview counts and identifies line-ending changes including mixed files and EOF', () => {
  for (const [from, to, oldLabel, newLabel] of [
    ['\r\n', '\n', 'CRLF', 'LF'], ['\n', '\r\n', 'LF', 'CRLF'],
    ['\r', '\n', 'CR', 'LF'], ['\n', '', 'LF', '줄바꿈 없음'],
  ]) {
    const before = '유지\n변경' + from, after = '유지\n변경' + to;
    const diff = renderDiff(before, after, { maxLines: 2 });
    assert.deepEqual([diff.removed, diff.added], [1, 1]);
    assert.ok(diff.fullLines.some(line => line.includes('- 변경') && line.includes('[' + oldLabel + ']')));
    assert.ok(diff.fullLines.some(line => line.includes('+ 변경') && line.includes('[' + newLabel + ']')));
    assert.ok(diff.lines.every(line => !line.includes('\r')));
    assert.match(diff.lines.at(-1), /줄 더/);
  }
  const same = renderDiff('a\r\nb\n', 'a\r\nb\n');
  assert.deepEqual([same.added, same.removed, same.fullLines.length], [0, 0, 0]);
  const ordinary = renderDiff('a\r\n', 'b\r\n');
  assert.ok(ordinary.fullLines.every(line => !line.includes('[CRLF]')));
});

test('16 F1 and Ctrl+O keep Korean draft and restore dock after resize',async t=>{
 const {editor,key,screen}=terminal(t);
 const result=editor.readLine({prompt:()=>'> ',history:[],header:()=>['club · F1 홈'],
   onHome:()=>editor.viewLines('홈',['/team','/mode']),onLogs:()=>editor.viewLines('기록',['read_file'])});
 key('동아리 작업');
 editor.dispatch('',{name:'f1'});assert.match(screen(),/\/team/);
 editor.dispatch('',{name:'escape'});
 editor.out.columns=42;editor.out.emit('resize');
 assert.match(screen(),/F1 홈/);
 key('\x0f');assert.match(screen(),/read_file/);
 editor.dispatch('',{name:'escape'});key('\r');
 assert.equal(await result,'동아리 작업');
});

test('16 fast Korean input after Esc keeps first syllable',async t=>{
 const {editor,key}=terminal(t);
 const result=editor.readLine({prompt:()=>'> ',history:[]});
 key('\x1b');await new Promise(r=>setTimeout(r,120));
 key('동아리 작업');key('\r');assert.equal(await result,'동아리 작업');
});
