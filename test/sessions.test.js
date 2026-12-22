import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { after, mock, test } from 'node:test';

const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'ollacode-sessions-'));
after(() => fs.rmSync(profile, { recursive: true, force: true }));
const home = mock.method(os, 'homedir', () => profile);
const { SESSIONS_DIR, newSession, saveSession, listSessions } = await import('../src/sessions.js');
const {unseal}=await import('../src/vault.js');
home.mock.restore();
function snapshot(file,id){
 const raw=fs.readFileSync(file,'utf8');
 assert.ok(raw.startsWith('olla1.')&&!raw.includes('첫 메시지'));
 return JSON.parse(unseal(raw,'session:'+id));
}

function firstTurn() {
  const session = newSession(profile, 'test-model');
  session.messages.push({ role: 'system', content: 'system' }, { role: 'user', content: '첫 메시지' });
  saveSession(session);
  return { session, file: path.join(SESSIONS_DIR, session.id + '.json') };
}

function saved(id) {
  return listSessions(profile).filter((session) => session.id === id);
}

test('reads a session without a backup and lists the latest turn only once after rotation', () => {
  const { session, file } = firstTurn();
  const original = snapshot(file,session.id);
  assert.deepEqual(saved(session.id), [original]);
  assert.equal(fs.existsSync(file + '.previous'), false);
  session.messages.push({ role: 'assistant', content: '두 번째 메시지' });
  saveSession(session);
  assert.deepEqual(snapshot(file + '.previous',session.id), original);
  assert.deepEqual(saved(session.id).map((s) => s.messages), [session.messages.slice(1)]);
});

test('resumes a valid backup when the primary is truncated, invalid or missing', () => {
  const { session, file } = firstTurn();
  const original = saved(session.id);
  session.messages.push({ role: 'assistant', content: '다음 턴' });
  saveSession(session);
  for (const invalid of ['{"messages":', '{}']) {
    fs.writeFileSync(file, invalid);
    assert.deepEqual(saved(session.id), original);
  }
  saveSession(session);
  assert.deepEqual(snapshot(file + '.previous',session.id), original[0]);
  fs.unlinkSync(file);
  assert.deepEqual(saved(session.id), original);
});

test('a failed primary replacement preserves the last completed turn and removes staging files', (t) => {
  const { session, file } = firstTurn();
  const original = saved(session.id);
  session.messages.push({ role: 'assistant', content: '저장 중인 턴' });
  const rename = fs.renameSync;
  t.mock.method(fs, 'renameSync', (from, to) => {
    if (to === file) throw new Error('simulated replacement failure');
    return rename(from, to);
  });
  assert.throws(() => saveSession(session), /simulated replacement failure/);
  assert.deepEqual(saved(session.id), original);
  assert.deepEqual(fs.readdirSync(SESSIONS_DIR).filter((f) => f.endsWith('.tmp')), []);
});
