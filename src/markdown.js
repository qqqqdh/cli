// Streams model output to the terminal and re-renders each finished line as styled markdown.
import { bold, cyan, gray, italic, magenta, underline, strWidth } from './ui.js';

export class MarkdownStream {
  constructor({ out = process.stdout, bullet = cyan('● '), indent = '  ' } = {}) {
    this.out = out;
    this.bullet = bullet;
    this.indent = indent;
    this.buf = '';
    this.inCode = false;
    this.started = false;
    this.partialWidth = 0;
  }

  get cols() { return Math.max(20, this.out.columns || 80); }

  prefix() {
    const p = this.started ? this.indent : this.bullet;
    this.started = true;
    return p;
  }

  push(text) {
    if (!this.out.isTTY) { this.out.write(text); this.started = true; return; }
    for (const part of text.split(/(\n)/)) {
      if (part === '\n') {this.endLine();this.out.chatDock?.();}
      else if (part) {
        const scroll=this.out.scrollback;
        if (!this.buf) { this.linePrefix = this.prefix(); if(!scroll?.offset)this.out.write(this.linePrefix); this.partialWidth = strWidth(this.linePrefix); }
        this.buf += part;
        const width=strWidth(part);
        if(scroll)scroll.partial=this.linePrefix+this.buf;
        if(scroll?.offset){this.partialWidth+=width;continue;}
        const wraps=this.out.chatDock&&Math.floor((this.partialWidth+width-1)/this.cols)>Math.floor((this.partialWidth-1)/this.cols);
        if(wraps)this.out.write('\x1b7\x1b[1B\r\x1b[J\x1b8');
        this.out.write(part);
        this.partialWidth+=width;
        if(wraps)this.out.chatDock();
      }
    }
  }

  endLine() {
    const scroll=this.out.scrollback;
    if(scroll)scroll.partial='';
    if (!this.buf) {
      // Empty line: keep paragraph spacing but avoid a dangling bullet.
      if (this.started) {scroll?.append('');if(!scroll?.offset)this.out.write('\n');}
      return;
    }
    // Rewind over the raw text and print the formatted line.
    const formatted=this.linePrefix+this.format(this.buf);
    scroll?.append(formatted);
    if(scroll?.offset){this.buf='';this.partialWidth=0;return;}
    if(this.partialWidth>=this.cols*((this.out.rows||24)-(this.out.statusRows||0)-(this.out.chatDock?(this.out.statusRows?4:6):0))){this.out.write('\n');this.buf='';this.partialWidth=0;return;}
    const up = Math.floor((this.partialWidth - 1) / this.cols);
    this.out.write((up > 0 ? '\x1b['+up+'A' : '') + '\r\x1b[J' + formatted + '\n');
    this.buf = '';
    this.partialWidth = 0;
  }

  end() {
    if (!this.out.isTTY) { if (this.started) this.out.write('\n'); return; }
    if (this.buf) {this.endLine();this.out.chatDock?.();}
  }

  format(line) {
    const fence = line.match(/^\s*```(.*)$/);
    if (fence) {
      this.inCode = !this.inCode;
      return cyan(this.inCode ? '│ '+(fence[1].trim() || 'code') : '│');
    }
    if (this.inCode) return cyan('│ ') + line;
    if(/^\s*\|.+\|\s*$/.test(line)){
      const cells=line.trim().slice(1,-1).split(/(?<!\\)\|/).map(c=>c.trim().replace(/\\\|/g,'|'));
      if(cells.every(c=>/^:?-+:?$/.test(c)))return gray('─'.repeat(Math.min(56,this.cols-4)));
      return cells.map((c,i)=>i?inline(c):cyan(inline(c))).join(gray('  │  '));
    }
    let m;
    if ((m = line.match(/^(#{1,6})\s+(.*)$/))) return bold(m[1].length <= 2 ? magenta(inline(m[2])) : inline(m[2]));
    if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(line)) return gray('─'.repeat(Math.min(40, this.cols - 4)));
    if ((m = line.match(/^(\s*)>\s?(.*)$/))) return `${m[1]}${gray('│ ')}${italic(inline(m[2]))}`;
    if ((m = line.match(/^(\s*)[-*+]\s+(\[[ xX]\]\s+)?(.*)$/))) {
      const box = m[2] ? (/x/i.test(m[2]) ? '☑ ' : '☐ ') : '';
      return `${m[1]}${cyan('•')} ${box}${inline(m[3])}`;
    }
    if ((m = line.match(/^(\s*)(\d+)[.)]\s+(.*)$/))) return `${m[1]}${cyan(m[2] + '.')} ${inline(m[3])}`;
    return inline(line);
  }
}

function inline(s) {
  return s
    .replace(/`([^`]+)`/g, (_, c) => cyan(' '+c+' '))
    .replace(/\*\*([^*]+)\*\*/g, (_, b) => bold(b))
    .replace(/(^|[^*\w])\*([^*\s][^*]*)\*(?!\w)/g, (_, p, i) => p + italic(i))
    .replace(/\[([^\]]+)\]\((https?:[^)]+)\)/g, (_, t, u) => `${underline(t)} ${gray(`(${u})`)}`);
}

/** Indented dim stream for "thinking" output. */
export class ThinkingStream {
  constructor(out = process.stdout) { this.out = out; this.started = false; this.line=''; }
  push(text) {
    const chunk=(this.started?'':'✻ ')+text.replace(/\n/g,'\n  ');
    this.started=true;
    const scroll=this.out.scrollback;
    if(scroll){
      const parts=(this.line+chunk).split('\n');
      this.line=parts.pop();
      for(const line of parts)scroll.append(gray(line));
      scroll.partial=gray(this.line);
    }
    if(!scroll?.offset)this.out.write(gray(chunk));
  }
  end() {
    if(!this.started)return;
    const scroll=this.out.scrollback;
    if(scroll){scroll.append(gray(this.line));scroll.partial='';}
    if(!scroll?.offset)this.out.write('\n');
    this.started=false;
  }
}
