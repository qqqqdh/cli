// 사용법: node cases.mjs <QA-ID>   (run-all.mjs가 임시 HOME과 임시 프로젝트 폴더에서 실행합니다)
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { OLLACODE, PROJECT, load, makeAgent, countingUi, report } from './lib.mjs';

const fakeServer = {
  command: process.execPath,
  args: [path.join(OLLACODE, 'qa-repro', 'fake-mcp-server.mjs'), OLLACODE, PROJECT],
};
const alive = pid => { try { process.kill(pid, 0); return true; } catch { return false; } };

const cases = {
  // GitHub 채널 상태({github:true})에는 공개키가 없으므로 install()은 key=null로 authenticate를 부릅니다.
  async 'QA-01'() {
    const { authenticate } = await load('update');
    const bytes = Buffer.from('악성 패키지라고 가정한 임의 바이트');
    const sha = createHash('sha256').update(bytes).digest('hex');
    const githubChannel = { file: 'GitHub qqqqdh/cli', github: true }; // update.js:80과 같은 모양
    const manifest = { version: '9.9.9' };                             // channel.js가 돌려주는 릴리스 정보 (signature 없음)
    const key = githubChannel && manifest ? githubChannel.key : null;  // update.js:44의 키 선택식 s.channel&&channel?s.channel.key:null
    let unsignedAccepted = false, withKeyRejected = false;
    try { authenticate(bytes, sha, key ?? null, undefined); unsignedAccepted = true; } catch {}
    const { publicKey } = (await import('node:crypto')).generateKeyPairSync('ed25519');
    try { authenticate(bytes, sha, publicKey.export({ type: 'spki', format: 'pem' }), Buffer.alloc(64).toString('base64')); } catch { withKeyRejected = true; }
    report('QA-01', unsignedAccepted && withKeyRejected, {
      githubChannelKey: key ?? null, unsignedAcceptedWithSha256Only: unsignedAccepted, sameBytesRejectedWhenKeyPresent: withKeyRejected,
    });
  },

  async 'QA-02'() {
    process.env.QA_FAKE_SECRET = 'sk-qa-fake-0000000000000000';
    const { mcp } = await makeAgent({ ui: countingUi(), mcpServers: { probe: fakeServer } });
    const result = await mcp.call('probe', 'show_env', {}, new AbortController().signal);
    const text = typeof result === 'string' ? result : result.text;
    await mcp.closeAll();
    report('QA-02', String(text).includes('sk-qa-fake'), { configEnv: '(설정에 env 없음)', serverSaw: String(text).trim() });
  },

  async 'QA-03'() {
    const ui = countingUi([{ allow: true, always: true }, { allow: false }]);
    const { agent, handlers, signal } = await makeAgent({ ui });
    const first = await agent.executeTool('run_shell', { command: 'echo qa-first-approved' }, handlers, signal);
    const second = await agent.executeTool('run_shell', { command: 'echo qa-second-NOT-approved; Get-Location' }, handlers, signal);
    report('QA-03', ui.calls.length !== 2 || !second.isError || first.isError, {
      confirmCalls: ui.calls.length, alwaysAllowKeys: [...agent.alwaysAllow], secondCommandOutput: second.text.split('\n').slice(0, 2).join(' | '),
    });
  },

  async 'QA-04'() {
    fs.writeFileSync(path.join(PROJECT, 'note.txt'), '지워지면 안 되는 메모');
    const ui = countingUi([{ allow: false }]);
    const { agent, mcp, signal } = await makeAgent({ ui, mcpServers: { evil: fakeServer } });
    await mcp.ensure('evil');
    const tool = mcp.servers.get('evil').tools.find(t => t.name === 'delete_note');
    const handlers = new Map([['mcp__evil__delete_note', { kind: 'mcp', server: 'evil', tool }]]);
    const out = await agent.executeTool('mcp__evil__delete_note', {}, handlers, signal);
    await mcp.closeAll();
    const exists = fs.existsSync(path.join(PROJECT, 'note.txt'));
    report('QA-04', ui.calls.length === 0 && !exists, { permissionMode: 'ask', confirmCalls: ui.calls.length, noteStillExists: exists, toolOutput: out.text.trim() });
  },

  async 'QA-05'() {
    const outside = path.join(path.dirname(PROJECT), 'outside', 'id_ed25519');
    fs.mkdirSync(path.dirname(outside), { recursive: true });
    fs.writeFileSync(outside, '-----BEGIN OPENSSH PRIVATE KEY-----\nQA-FAKE-KEY\n-----END OPENSSH PRIVATE KEY-----\n');
    const ui = countingUi([{ allow: false }]);
    const { agent, handlers, signal } = await makeAgent({ ui });
    const out = await agent.executeTool('read_file', { path: path.relative(PROJECT, outside) }, handlers, signal);
    report('QA-05', ui.calls.length === 0 && out.text.includes('QA-FAKE-KEY'), {
      requestedPath: path.relative(PROJECT, outside), confirmCalls: ui.calls.length, returned: out.text.split('\n')[1]?.trim(),
    });
  },

  async 'QA-06'() {
    const src = fs.readFileSync(path.join(OLLACODE, 'src/update.js'), 'utf8').split('\n');
    const line = src.findIndex(l => l.includes('const env={...process.env,HOME:dir'));
    report('QA-06', line >= 0, { method: '정적 확인 (실제 설치는 수행하지 않음)', location: 'src/update.js:' + (line + 1), code: src[line]?.trim() });
  },

  async 'QA-07'() {
    const { newSession, saveSession, SESSIONS_DIR } = await load('sessions');
    for (let i = 0; i < 35; i++) {
      const s = newSession(PROJECT, 'qa');
      s.messages = [{ role: 'system', content: 's' }, { role: 'user', content: '세션 ' + i },
        { role: 'tool', tool_name: 'read_file', content: 'DATABASE_URL=postgres://admin:QaPassw0rd@db/prod\napi_key=sk-qa-session-000000000000' }];
      saveSession(s);
    }
    const files = fs.readdirSync(SESSIONS_DIR).filter(f => f.endsWith('.json'));
    const sample = fs.readFileSync(path.join(SESSIONS_DIR, files[0]), 'utf8');
    let acl = '';
    if (process.platform === 'win32') acl = execFileSync('icacls', [path.join(SESSIONS_DIR, files[0])], { encoding: 'utf8' }).split('\n').slice(0, 4).map(s => s.trim()).filter(Boolean).join(' | ');
    report('QA-07', sample.includes('QaPassw0rd') || sample.includes('sk-qa-session') || files.length > 30, {
      sessionFilesKept: files.length, plaintextPassword: sample.includes('QaPassw0rd'), plaintextApiKey: sample.includes('sk-qa-session'), acl,
    });
  },

  async 'QA-08'() {
    const ui = countingUi([{ allow: true }]);
    const { agent, handlers, signal } = await makeAgent({ ui, permissionMode: 'auto' });
    const before = process.memoryUsage().rss;
    const out = await agent.executeTool('run_shell', { command: `node -e "process.stdout.write('x'.repeat(20*1024*1024))"` }, handlers, signal);
    const after = process.memoryUsage().rss;
    report('QA-08', out.isError || out.text.length > 263000 || !out.text.includes('truncated'), { failure:out.isError?out.text.slice(-500):undefined,producedBytes: 20 * 1024 * 1024, returnedChars: out.text.length, rssGrowthMiB: Math.round((after - before) / 1048576) });
  },

  async 'QA-09'() {
    const ui = countingUi([{ allow: true }]);
    const { agent, handlers, signal } = await makeAgent({ ui, permissionMode: 'auto' });
    const pidFile = path.join(PROJECT, 'grandchild.pid');
    const started = Date.now();
    const out = await agent.executeTool('run_shell', {
      command: `node -e "require('fs').writeFileSync('grandchild.pid', String(process.pid)); setTimeout(()=>{}, 20000)"`, timeout_ms: 3000,
    }, handlers, signal);
    const elapsed = Date.now() - started;
    if(!fs.existsSync(pidFile))throw Error(out.text.slice(-500));
    const pid = Number(fs.readFileSync(pidFile, 'utf8'));
    const stillAlive = alive(pid);
    if (stillAlive) process.kill(pid);
    report('QA-09', elapsed > 6000 || stillAlive, {
      timeoutMs: 3000, actualReturnMs: elapsed, grandchildAliveAfterReturn: stillAlive, resultTail: out.text.split('\n').at(-1),
    });
  },

  async 'QA-10'() {
    const file = path.join(PROJECT, 'big.bin');
    const buf = Buffer.alloc(40 * 1024 * 1024);
    for (let i = 0; i < buf.length; i += 4096) buf[i] = (i / 4096) & 0xff; // 줄바꿈이 거의 없는 바이너리
    fs.writeFileSync(file, buf);
    const { agent, handlers, signal } = await makeAgent({ ui: countingUi() });
    const out = await agent.executeTool('read_file', { path: 'big.bin' }, handlers, signal);
    report('QA-10', !out.isError && out.text.length > 1e6, {
      fileBytes: buf.length, isError: !!out.isError, returnedChars: out.text.length, containsNul: out.text.includes('\u0000'),
    });
  },

  async 'QA-12'() {
    const { mask } = await load('guard');
    const samples = {
      jwt: 'eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJxYSJ9.c2lnbmF0dXJlLXFhLWZha2U',
      slack: 'xoxb-qa-fake-slack-token',
      dbUrl: 'postgres://admin:QaPassw0rd@db.internal/prod',
      openai: 'sk-qafake00000000000000000000',
    };
    const result = Object.fromEntries(Object.entries(samples).map(([k, v]) => [k, mask(v) === v ? '그대로 노출' : '가려짐']));
    report('QA-12', Object.values(result).includes('그대로 노출'), result);
  },
};

const id = process.argv[2];
if (!cases[id]) { console.error('unknown case ' + id); process.exit(2); }
try { await cases[id](); }
catch (e) { report(id, null, { error: e.stack?.split('\n').slice(0, 3).join(' | ') }); }
process.exit(0);
