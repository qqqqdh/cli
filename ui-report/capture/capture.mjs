// Ollacode TUI를 가짜 TTY(100x30)로 실행해 ANSI 출력과 화면 시점 표시(marker)를 기록합니다.
// 사용법: node capture.mjs <ollacode 패키지 루트> <샘플 프로젝트> <출력 json>
import os from 'node:os';
import fs from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

const [root, project, outFile] = process.argv.slice(2).map(p => path.resolve(p));
const home = fs.mkdtempSync(path.join(os.tmpdir(), 'olla-ui-'));
process.env.USERPROFILE = process.env.HOME = home;
process.env.TERM = 'xterm-256color';
process.env.FORCE_COLOR = '1';
delete process.env.NO_COLOR;
delete process.env.OLLACODE_INLINE;
fs.mkdirSync(path.join(home, '.ollacode'));
fs.writeFileSync(path.join(home, '.ollacode/config.json'), JSON.stringify({ warmup: false, model: 'llama3.1:8b', ...(process.env.ERR ? { ollamaHost: 'http://127.0.0.1:1' } : {}) }));
process.chdir(project);
for (const s of [process.stdin, process.stdout]) Object.defineProperty(s, 'isTTY', { value: true });
const COLS = Number(process.env.COLS || 100);
Object.defineProperty(process.stdout, 'columns', { value: COLS });
Object.defineProperty(process.stdout, 'rows', { value: 30 });
process.stdin.setRawMode = () => process.stdin;

const load = f => import(pathToFileURL(path.join(root, 'src', f + '.js')).href);
const { Editor } = await load('editor');
const { Agent } = await load('agent');
const { main } = await load('index');

let buf = '';
const marks = [];
const realWrite = process.stdout.write.bind(process.stdout);
process.stdout.write = (s, ...rest) => { buf += String(s); const cb = rest.find(x => typeof x === 'function'); cb?.(); return true; };
const mark = name => marks.push({ name, offset: buf.length });
const wait = ms => new Promise(r => setTimeout(r, ms));
let ed;
const key = (s, k) => ed.dispatch(s, k ?? { name: s });
const type = text => ed.dispatch(text, { name: 'paste' });

// 입력창이 열릴 때마다 실행할 단계
const lineSteps = process.env.ERR ? [
  async () => { mark('e1-start'); type('src/calc.js 설명해줘'); key('', { name: 'return' }); },
  async () => { mark('e2-error'); type('/status'); key('', { name: 'return' }); },
  async () => { mark('e3-status'); key('', { name: 'd', ctrl: true }); },
] : [
  async () => { mark('01-start'); type('/'); await wait(150); mark('02-slash-menu'); key('', { name: 'backspace' });
    type('/help'); key('', { name: 'return' }); },
  async () => { mark('03-help'); type('/home'); key('', { name: 'return' }); },
  async () => { type('/model'); key('', { name: 'return' }); },
  async () => { type('src/calc.js의 divide에서 0으로 나누면 오류를 던지게 고쳐줘'); await wait(100); mark('06-typing');
    key('', { name: 'return' }); },
  async () => { mark('09-after-edit'); type('/changes'); key('', { name: 'return' }); await wait(600); mark('10-changes'); key('q', { name: 'q' }); },
  async () => { mark('11-end'); key('', { name: 'd', ctrl: true }); },
  async () => { key('', { name: 'd', ctrl: true }); },
];
// 모달(선택 메뉴, 전체 보기)이 열리면 제목으로 이름을 붙여 기록하고 닫습니다.
let li = 0;
const origRead = Editor.prototype.readLine;
Editor.prototype.readLine = function (o) {
  ed = this;
  const p = origRead.call(this, o);
  const step = lineSteps[li++];
  setTimeout(() => step ? step().catch(e => realWrite('step error ' + e.stack + '\n')) : key('', { name: 'd', ctrl: true }), 300);
  return p;
};
let approvals = 0, modal = 0;
const close = () => { key('', { name: 'escape' }); };
for (const m of ['viewLines', 'select']) {
  const orig = Editor.prototype[m];
  Editor.prototype[m] = function (title, ...rest) {
    ed = this;
    const p = orig.call(this, title, ...rest);
    const plain = String(title).replace(/\x1b\[[0-9;]*m/g, '');
    setTimeout(async () => {
      if (m === 'select' && /줄 추가/.test(plain)) {
        approvals++;
        if (process.env.FULLDIFF && approvals === 1) { mark('08-approval'); key('d', { name: 'd' });
          await wait(500); mark('08b-full-diff'); key('q', { name: 'q' }); return; }
        mark(approvals === 1 ? '08-approval' : '08c-approval-again');
        const yes=process.env.FULLDIFF?'y':'1';
        key(yes,{name:yes});
        return;
      }
      mark(String(++modal).padStart(2, '0') + 'm-' + m + '-' + plain.slice(0, 20).replace(/[^\p{L}\p{N}]+/gu, '_'));
      close();
    }, 300);
    return p;
  };
}

// 결정적인 가짜 모델: 파일 읽기 → 편집 → 요약
let turn = 0;
if (!process.env.ERR) Agent.prototype.chat = async function* () {
  turn++;
  const words = s => s.split(/(?<=\s)/);
  if (turn === 1) {
    for (const w of words('먼저 파일을 확인하겠습니다.')) { await wait(15); yield { message: { content: w } }; }
    yield { done: true, prompt_eval_count: 1200, eval_count: 12, message: { tool_calls: [{ function: { name: 'read_file', arguments: { path: 'src/calc.js' } } }] } };
  } else if (turn === 2) {
    await wait(200); mark('07-working');
    yield { done: true, prompt_eval_count: 1400, eval_count: 40, message: { content: '', tool_calls: [{ function: { name: 'edit_file', arguments: {
      path: 'src/calc.js', old_string: 'export function divide(a, b) { return a / b; }',
      new_string: "export function divide(a, b) {\n  if (b === 0) throw new RangeError('0으로 나눌 수 없습니다');\n  return a / b;\n}" } } }] } };
  } else {
    const text = '`divide`에 0 검사를 추가했습니다.\n\n- **변경:** `b === 0`이면 `RangeError`를 던집니다.\n- **확인:** `node --test`로 테스트를 실행해 보세요.\n\n```js\ndivide(1, 0); // RangeError\n```\n';
    for (const w of words(text)) { await wait(10); yield { message: { content: w } }; }
    yield { done: true, prompt_eval_count: 1600, eval_count: 60, eval_duration: 2e9, prompt_eval_duration: 5e8, message: {} };
  }
};

process.exit = code => { finish(code); };
let finished = false;
function finish(code) {
  if (finished) return; finished = true;
  mark('99-exit');
  fs.writeFileSync(outFile, JSON.stringify({ cols: COLS, rows: 30, marks, data: buf }));
  realWrite(`captured ${buf.length} bytes, marks: ${marks.map(m => m.name).join(', ')} (exit ${code})\n`);
  process.reallyExit(0);
}
setTimeout(() => finish('timeout'), 60000);
await main(['--no-mcp']).catch(e => realWrite('main error ' + e.stack + '\n'));
finish('returned');
