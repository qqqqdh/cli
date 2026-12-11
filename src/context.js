// The transcript is the source of truth. A checkpoint only changes what is sent to Ollama.
const textTokens = (text) => Math.ceil(Buffer.byteLength(text ?? '', 'utf8') / 3);
const toolContent = (m) => m.role === 'tool' && m.toolSummary ? m.toolSummary : m.content;

function messageTokens(m) {
  return 5 + textTokens(toolContent(m)) + (m.tool_calls ? textTokens(JSON.stringify(m.tool_calls)) : 0)
    + (m.images?.length ?? 0) * 768;
}

export function estimatedTokens(messages, tools = []) {
  const schemas = tools.length ? textTokens(JSON.stringify(tools)) : 0;
  return messages.reduce((n, m) => n + messageTokens(m), schemas);
}

export function validCheckpoint(history, point) {
  return point && Number.isInteger(point.end) && point.end > 1 && point.end <= history.length
    && history[point.end]?.role !== 'tool' && typeof point.summary === 'string' && point.summary.trim().length > 0;
}

export function contextMessages(history, checkpoint) {
  let start = 1;
  const messages = [history[0]];
  if (validCheckpoint(history, checkpoint)) {
    start = checkpoint.end;
    messages.push({ role: 'user', content: '[이전 대화 요약]\n' + checkpoint.summary },
      { role: 'assistant', content: '요약을 참고해 이어가겠습니다.' });
    // When one user turn contains many tool rounds, keep its actual request before the surviving calls.
    if (history[start] && history[start].role !== 'user') {
      for (let i = start - 1; i >= 1; i--) {
        if (history[i].role === 'user') { messages.push(history[i]); break; }
      }
    }
  }
  for (let i = start; i < history.length; i++) {
    const m = history[i];
    if (m.role === 'tool' && m.toolSummary) {
      const { toolSummary, ...wire } = m;
      messages.push({ ...wire, content: toolSummary });
    } else messages.push(m);
  }
  return messages;
}

// Cut only at a user boundary or before an entire assistant-call/tool-results group.
export function historyBoundary(history, checkpoint, tokens, numCtx) {
  if (tokens < numCtx * 0.75) return 0;
  const start = validCheckpoint(history, checkpoint) ? checkpoint.end : 1;
  const currentUser = history.findLastIndex((m) => m.role === 'user');
  let removed = 0, candidate = 0;
  for (let i = start + 1; i < history.length; i++) {
    if (i - 1 !== currentUser) removed += messageTokens(history[i - 1]);
    const next = history[i];
    if (next.role !== 'user' && !(i > currentUser && next.role === 'assistant' && next.tool_calls?.length)) continue;
    if (removed < Math.min(192, numCtx * 0.12)) continue;
    candidate = i;
    if (tokens - removed <= numCtx * 0.5) break;
  }
  return candidate;
}

// Keep both ends and diagnostic lines from the middle of oversized logs.
export function excerpt(text, limit) {
  if (text.length <= limit) return text;
  const part = Math.floor((limit - 6) / 3);
  if (part < 1) return text.slice(0, limit);
  const body = text.slice(part, -part);
  const hits = [];
  let used = 0;
  for (const match of body.matchAll(/^.*(?:error|failed|exception|warning|오류|실패|경고).*$/gim)) {
    const line = match[0].slice(0, part - used);
    hits.push(line);
    used += line.length + 1;
    if (used >= part) break;
  }
  const middle = hits.length ? hits.join('\n') : body.slice(Math.floor((body.length - part) / 2), Math.floor((body.length - part) / 2) + part);
  return [text.slice(0, part), middle, text.slice(-part)].join('\n…\n');
}

// A generated paraphrase can omit a literal error code. Carry bounded verbatim evidence as well.
export function keepDiagnostics(summary, source, limit) {
  const levels = /\b(?:fatal|error|exception|failed|panic|exit (?:code |status )?[1-9]\d*)\b|오류|실패/gi;
  let first = '', last = '';
  for (let match; (match = levels.exec(source));) {
    const newline = source.indexOf('\n', match.index);
    const end = newline < 0 ? source.length : newline;
    const start = Math.max(source.lastIndexOf('\n', match.index) + 1, match.index - Math.floor(limit / 4));
    last = source.slice(start, Math.min(end, start + limit)).trim();
    first ||= last;
    levels.lastIndex = end + 1;
  }
  const lines = [...new Set([first, last])].filter((line) => line && !summary.includes(line));
  if (!lines.length) return summary;
  return summary + '\n[원문 진단]\n' + lines.map((line) => line.slice(0, Math.floor(limit / lines.length))).join('\n');
}

export function historyNotes(history, checkpoint, end, limit) {
  const prior = validCheckpoint(history, checkpoint) ? checkpoint : null;
  const previous = prior ? excerpt(prior.summary, Math.floor(limit / 3)) + '\n\n' : '';
  const notes = [];
  for (const m of history.slice(prior?.end ?? 1, end)) {
    const calls = (m.tool_calls ?? []).map((c) =>
      `${c.function?.name} ${excerpt(JSON.stringify(c.function?.arguments ?? {}), 300)}`).join(', ');
    const images = m.images?.length ? ` [이미지 ${m.images.length}개]` : '';
    notes.push(`${m.role}${m.tool_name ? '/' + m.tool_name : ''}: ${excerpt(toolContent(m) ?? '', 1600)}${images}${calls ? '\n' + calls : ''}`);
  }
  return previous + excerpt(notes.join('\n\n'), limit - previous.length);
}
