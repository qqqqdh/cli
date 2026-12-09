import assert from 'node:assert/strict';
import { PassThrough, Writable } from 'node:stream';
import { test } from 'node:test';
import { Editor } from '../src/editor.js';
import { renderDiff } from '../src/diff.js';
import { fileMentions } from '../src/files.js';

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
