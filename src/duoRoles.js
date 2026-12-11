import { providers } from './providers.js';

export const duoVersion = '1.1.0';
export const rolePattern = '^(?:ollama/[a-zA-Z0-9][a-zA-Z0-9_.:/-]*|(?:codex|claude|antigravity)(?:/[a-zA-Z0-9][a-zA-Z0-9_.:/-]*)?)$';

export function parseRole(selector) {
  if (typeof selector !== 'string' || selector.length > 200 || !new RegExp(rolePattern).test(selector) || /\s/.test(selector)) {
    throw new Error('Duo 역할에는 ' + providers.filter(p => p !== 'ollama').join(', ') + ' 또는 ollama/모델명을 입력하세요.');
  }
  const [provider, ...rest] = selector.split('/');
  return { provider, model: rest.length ? rest.join('/') : undefined };
}

export function parseDuoCommand(arg = '') {
  const match = /^(plan|sprint)\s+([\s\S]+)$/.exec(arg.trim());
  if (!match) throw new Error('사용법: /duo plan|sprint [--architect 역할] [--reviewer 역할] 요청');
  let goal = match[2].trim();
  const roles = {};
  while (/^--(?:architect|reviewer)\b/.test(goal)) {
    const option = /^--(architect|reviewer)\s+(\S+)(?:\s+|$)/.exec(goal);
    if (!option || Object.hasOwn(roles, option[1])) throw new Error('Duo 역할 옵션과 모델명을 확인하세요.');
    parseRole(option[2]);
    roles[option[1]] = option[2];
    goal = goal.slice(option[0].length);
  }
  if (!goal.trim()) throw new Error('Duo에 전달할 작업 요청이 필요합니다.');
  return { name: 'duo_' + match[1], args: { ...roles, goal } };
}

export function assignedFiles(report) {
  const line = report.split(/\r?\n/).findLast(s => /^DUO_FILES:\s*/.test(s.trim()));
  let files;
  try { files = JSON.parse(line.trim().slice('DUO_FILES:'.length)); } catch {}
  for (const role of ['architect', 'reviewer']) {
    if (!Array.isArray(files?.[role]) || files[role].length > 128 || files[role].some(p =>
      typeof p !== 'string' || !p || /[\\:*?]/.test(p) || p.replace(/\/$/, '').split('/').some(s => !s || s === '.' || s === '..'))) {
      throw new Error('계획 리뷰에서 역할별 상대 파일 경로(DUO_FILES)를 확인할 수 없습니다.');
    }
  }
  return files;
}

export function ownsPath(paths, relative) {
  const normalize = p => process.platform === 'win32' ? p.toLowerCase() : p;
  const name = normalize(relative.replaceAll('\\', '/'));
  return paths.some(p => p.endsWith('/') ? name.startsWith(normalize(p)) : name === normalize(p));
}
