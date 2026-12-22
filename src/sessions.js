// Conversation persistence for /resume, --continue and /export.
import {privateDirectory,archiveOlder} from './privacy.js';
import {mask} from './guard.js';
import {seal,unseal} from './vault.js';
import fs from 'node:fs';
import path from 'node:path';
import { randomUUID } from 'node:crypto';
import { CONFIG_DIR } from './config.js';

export const SESSIONS_DIR = path.join(CONFIG_DIR, 'sessions');

export function newSession(cwd, model) {
  const now = new Date().toISOString();
  return { id: randomUUID().slice(0, 8), cwd, model, created: now, updated: now, title: '', messages: [] };
}

function readSnapshot(file, id) {
  let session;
  try {
    session = JSON.parse(unseal(fs.readFileSync(file, 'utf8'),'session:'+id));
  } catch (err) {
    if (err.code === 'ENOENT' || err instanceof SyntaxError) return null;
    throw err;
  }
  if (session?.id !== id || typeof session.updated !== 'string' || !Array.isArray(session.messages)) return null;
  return session;
}

function writeSnapshot(file, session) {
  const staged = `${file}.${randomUUID()}.tmp`;
  try {
    fs.writeFileSync(staged, seal(JSON.stringify(session,(k,v)=>typeof v==='string'?mask(v):v),'session:'+session.id), { flag: 'wx', mode: 0o600, flush: true });
    fs.renameSync(staged, file);
  } finally {
    fs.rmSync(staged, { force: true });
  }
}

export function saveSession(session) {
  const userMsgs = session.messages.filter((m) => m.role === 'user');
  if (!userMsgs.length) return;
  session.updated = new Date().toISOString();
  session.title ||= userMsgs[0].content.replace(/\s+/g, ' ').slice(0, 80);
  privateDirectory(SESSIONS_DIR);
  // Images are large and already on disk; keep only text in the saved transcript.
  const messages = session.messages.slice(1).map(({ images, ...m }) => (images ? { ...m, content: `${m.content}\n[이미지 ${images.length}개]` } : m));
  const file = path.join(SESSIONS_DIR, `${session.id}.json`);
  const previous = readSnapshot(file, session.id);
  if (previous) writeSnapshot(file + '.previous', previous);
  writeSnapshot(file, { ...session, messages,managed:1 });
  if(!previous)archiveOlder(SESSIONS_DIR,29,n=>{
    const f=path.join(SESSIONS_DIR,n);
    if(!fs.lstatSync(f,{throwIfNoEntry:false})?.isFile())return false;
    const item=readSnapshot(f,n.slice(0,-5));
    return item?.managed===1&&item.cwd===session.cwd&&item.id!==session.id;
  });
}

/** Newest first; sessions from `cwd` come before others. */
export function listSessions(cwd, limit = 30) {
  let files;
  try { files = fs.readdirSync(SESSIONS_DIR); } catch { return []; }
  const names = new Set(files.filter((f) => /\.json(?:\.previous)?$/.test(f)).map((f) => f.replace(/\.previous$/, '')));
  const sessions = [...names]
    .map((name) => {
      const id = path.basename(name, '.json');
      for (const candidate of [name, name + '.previous']) {
        try {
          const session = readSnapshot(path.join(SESSIONS_DIR, candidate), id);
          if (session) return session;
        } catch { /* Try the other snapshot if this one is unreadable. */ }
      }
      return null;
    })
    .filter(Boolean)
    .sort((a, b) => b.updated.localeCompare(a.updated));
  const here = sessions.filter((s) => s.cwd === cwd);
  return here.slice(0, limit);
}

export function exportMarkdown(messages) {
  const parts = [];
  for (const m of messages) {
    if (m.role === 'system') continue;
    if (m.role === 'user') parts.push(`## 🧑 사용자\n\n${m.content}`);
    else if (m.role === 'assistant') {
      if (m.content) parts.push(`## 🤖 ollacode\n\n${m.content}`);
      for (const c of m.tool_calls ?? []) parts.push(`> 🔧 \`${c.function.name}\` ${JSON.stringify(c.function.arguments)}`);
    } else if (m.role === 'tool') parts.push(`<details><summary>결과: ${m.tool_name}</summary>\n\n\`\`\`\n${m.content.slice(0, 4000)}\n\`\`\`\n</details>`);
  }
  return parts.join('\n\n') + '\n';
}

export function timeAgo(iso) {
  const s = (Date.now() - new Date(iso).getTime()) / 1000;
  if (s < 60) return '방금';
  if (s < 3600) return `${Math.floor(s / 60)}분 전`;
  if (s < 86400) return `${Math.floor(s / 3600)}시간 전`;
  return `${Math.floor(s / 86400)}일 전`;
}

export function archived(cwd){
  const dir=path.join(SESSIONS_DIR,'archive');
  if(!fs.existsSync(dir))return [];
  return fs.readdirSync(dir).sort().reverse().flatMap(n=>{
    const id=n.match(/^[\d.]+-([a-f0-9]{8})\.json$/)?.[1];
    if(!id)return [];
    const s=readSnapshot(path.join(dir,n),id)??readSnapshot(path.join(dir,n+'.previous'),id);
    return s?.cwd===cwd?[s]:[];
  });
}
