import { MarkdownStream, ThinkingStream } from './markdown.js';
import { logRow } from './reviewPanel.js';
import { renderDiff } from './diff.js';
import { dim, gray, red, yellow, println, spinner } from './ui.js';

export function editPreview({ before, after }) {
  return renderDiff(before ?? '', after, { maxLines: Math.max(1, (process.stdout.rows || 24) - 12) });
}

function toolResult({ label, preview, compact, auto, diff, path, result }) {
  if (diff) {
    println(logRow(diff.created ? '새 파일' : '수정', path, '+' + diff.added + ' -' + diff.removed + '  /changes'));
    if (auto && !compact) for (const line of diff.lines.slice(0, 4)) println(logRow('', line));
    return;
  }
  if (!compact) return println(logRow('결과', result.text));
  const failed = result.isError || /\[exit code [1-9]/.test(result.text);
  println(logRow(failed ? '실패' : '완료', label + ' · ' + (failed ? result.text : preview)));
}

export function terminalEvents() {
  let spin, md, think;
  return event => {
    const { type, text } = event;
    if (spin) {
      spin.stop();
      spin = null;
    }
    switch (type) {
      case 'busy': spin = spinner(text); break;
      case 'idle': break;
      case 'thinking':
        think ??= new ThinkingStream();
        think.push(text);
        break;
      case 'text':
        if (think?.started && !md?.started) { think.end(); println(); }
        md ??= new MarkdownStream();
        md.push(text);
        break;
      case 'response:end':
        if (!md?.started) think?.end();
        md?.end();
        md = think = null;
        break;
      case 'stats': {
        const { tokens, local, tps, prompt, context } = event;
        const speed = local ? ` · ${tps?.toFixed(1) ?? '?'} tok/s` : '';
        const duration = local ? ` ${prompt.secs.toFixed(1)}s` : '';
        println(dim(`  ${tokens} tokens${speed} · 프롬프트 ${prompt.tokens.toLocaleString()} tok${duration} · ctx ${context}%`));
        break;
      }
      case 'info': println(gray(text)); break;
      case 'warning': println(yellow(text)); break;
      case 'error': println(red('  ⎿ 오류: ' + text)); break;
      case 'denied': println(red('  ⎿ 거부됨') + (event.reason ? gray(' — ' + event.reason) : '')); break;
      case 'tool:preview': println(logRow(event.label, event.preview)); break;
      case 'tool:done': toolResult(event); break;
      case 'tool:error': println(red(logRow('오류', text))); break;
    }
  };
}
