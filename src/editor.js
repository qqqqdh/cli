// A small terminal line editor: live completion menu, multi-line input, history,
// bracketed paste, wide-character (Korean) aware cursor math, and arrow-key selection prompts.
import readline from 'node:readline';
import {mouseInput,Scrollback} from './scrollback.js';
import { green, red, cyan, gray, fitWidth, strWidth, stripAnsi, padEnd, charWidth } from './ui.js';

const MENU_ROWS = 8;

export function pasteParts(raw) {
  const source = raw.replace(/\r\n?/g, '\n');
  const count = source.split('\n').length;
  if (count < 6 && source.length < 1000) return Array.from(source);
  return [{ source, toString: () => `[붙여넣은 로그 · ${count}줄]` }];
}

export class Editor {
  constructor({ input = process.stdin, output = process.stdout } = {}) {
    this.in = input;
    this.out = output;
    this.handler = null;
    this.rowsAbove = 0; // cursor row inside the currently drawn region
    this.drawn = false;
    this.chunk = '';
    this.paste = null;
    this.typeahead = [];
    if(output.ollacodeScreen && output.isTTY){
      this.mouse=mouseInput(input,delta=>this.handler?.('',{name:'wheel',delta}));
      output.scrollback=new Scrollback(output);
      output.write('\x1b[?1000h\x1b[?1006h');
    }
    const keys=this.mouse?.keys??input;
    readline.emitKeypressEvents(keys,{escapeCodeTimeout:50});
    keys.prependListener('data', (d) => { this.chunk = String(d); this.chunkHandled = false; });
    keys.on('keypress', (s, key) => this.dispatch(s, key ?? {}));
    input.setRawMode?.(true);
    input.resume();
    this.out.write('\x1b[?2004h'); // bracketed paste
    this.onExit=()=>this.restore();
    this.onResize=()=>this.drawn && this.redraw?.();
    process.once('exit',this.onExit);
    this.out.on?.('resize',this.onResize);
  }

  restore() {
    if(this.restored)return;
    this.restored=true;
    process.off('exit',this.onExit);
    this.out.off?.('resize',this.onResize);
    if(this.mouse){
      this.out.write('\x1b[?1006l\x1b[?1000l');
      this.mouse.close();
      delete this.out.scrollback;
    }
    this.out.write('\x1b[?2004l');
    try { this.in.setRawMode?.(false); } catch {}
  }

  get cols() { return Math.max(20, this.out.columns || 80); }
  get bodyRows() { return (this.out.rows || 24) - (this.out.statusRows || 0); }

  dispatch(s, key) {
    if (key.name === 'paste-end' && this.paste !== null) {
      const source = this.paste.join('');
      this.paste = null;
      return this.handler?.(source, {name: 'paste'});
    }
    if (this.paste !== null) { this.paste.push(key.sequence ?? s ?? ''); return; }
    if (key.name === 'paste-start') { this.paste = []; return; }
    // Some terminals send a multiline clipboard in one unbracketed data event.
    const bulk = this.chunk.length >= 1000 || (this.chunk.length > 2 && /[\r\n]/.test(this.chunk));
    if (bulk && !this.chunk.includes('\x1b')) {
      if (this.chunkHandled) return;
      this.chunkHandled = true;
      return this.handler?.(this.chunk, {name: 'paste'});
    }
    this.handler?.(s, key);
  }

  /** Clears the drawn region so other output can be printed. */
  clearRegion() {
    if (!this.drawn) return;
    this.out.write((this.rowsAbove ? `\x1b[${this.rowsAbove}A` : '') + '\r\x1b[J');
    this.rowsAbove = 0;
    this.drawn = false;
  }

  /** Print a line above the active prompt/menu, then redraw it. */
  printAbove(text) {
    const active = this.drawn;
    this.clearRegion();
    this.out.scrollback?.append(text);
    this.out.write(text + '\n');
    if (active) this.redraw?.();
  }

  /**
   * Draw `lines` as the live region. The cursor is placed at (cursorLine, cursorCol) where
   * cursorCol is a display-column offset inside that line. Returns nothing.
   */
  draw(lines, cursorLine = lines.length - 1, cursorCol = null, final = false) {
    const cols = this.cols;
    let out = (this.rowsAbove ? `\x1b[${this.rowsAbove}A` : '') + '\r\x1b[J';
    let row = 0, targetRow = 0, targetCol = 0;
    lines.forEach((line, i) => {
      const w = strWidth(line);
      if (i === cursorLine) {
        const cw = cursorCol ?? w;
        targetRow = row + Math.floor(cw / cols);
        targetCol = cw % cols;
      }
      out += line;
      if (w > 0 && w % cols === 0) out += ' \r'; // leave the pending-wrap state predictably
      row += Math.floor(w / cols);
      if (i < lines.length - 1) { out += '\r\n'; row += 1; }
    });
    if (final) {
      this.out.scrollback?.append(lines.join('\n'));
      out += '\r\n';
      this.rowsAbove = 0;
      this.drawn = false;
    } else {
      const up = row - targetRow;
      out += (up > 0 ? `\x1b[${up}A` : '') + '\r' + (targetCol ? `\x1b[${targetCol}C` : '');
      this.rowsAbove = targetRow;
      this.drawn = true;
    }
    this.out.write(out);
  }

  /**
   * Read one input. Resolves with the text, `null` on Ctrl+C with empty input, or `undefined` on Ctrl+D.
   * @param {object} o
   * @param {() => string} o.prompt
   * @param {string[]} o.history  oldest first
   * @param {(ctx:{before:string, text:string}) => ({items:{label:string, value:string, desc?:string, submit?:boolean}[], replace:number}|null)} [o.complete]
   * @param {(width:number) => string[]} [o.header]  live status above the draft
   * @param {(display:string, source:string) => string[]} [o.footer]  lines under the input when no menu is open
   * @param {() => void} [o.onShiftTab]
   */
  readLine(o) {
    const prevHandler = this.handler;
    return new Promise((resolve) => {
      let chars = o.initial!==undefined ? Array.from(o.initial) : o.keepTypeahead === false ? [] : this.typeahead.splice(0);
      let cur = o.keepTypeahead===false ? 0 : Math.min(this.draftCursor??chars.length,chars.length);
      if(o.keepTypeahead!==false)delete this.draftCursor;
      const scroll=o.onTranscript && this.out.scrollback;
      let histIdx = null, draft = null;
      let navigated = false, menu = null, sel = 0, dismissed = null, historySearch = false;
      let escAt = 0;

      const text = () => chars.join('');
      const setText = (t) => { chars = Array.from(t); cur = chars.length; };
      const insert = (s) => { const a = Array.from(s); chars.splice(cur, 0, ...a); cur += a.length; };
      const submitted = () => chars.map((part) => part.source ?? part).join('');
      // Attachment ranges are UTF-16 offsets in the submitted text. A folded
      // paste occupies one cursor position but can contain several mentions.
      const removeMention = ({ start, end }) => {
        const next = [];
        let offset = 0, nextCursor = 0;
        for (const [i, part] of chars.entries()) {
          const source = part.source ?? part;
          const limit = offset + source.length;
          if (limit <= start || offset >= end) {
            next.push(part);
          } else if (part.source) {
            const kept = source.slice(0, Math.max(0, start - offset)) +
              source.slice(Math.max(0, end - offset));
            next.push(...pasteParts(kept));
          }
          if (i < cur) nextCursor = next.length;
          offset = limit;
        }
        chars = next;
        cur = nextCursor;
      };
      const insertPaste = (raw) => {
        const parts = pasteParts(raw);
        chars.splice(cur, 0, ...parts);
        cur += parts.length;
        histIdx = null;
        updateMenu();
        render();
      };

      const updateMenu = () => {
        navigated=false; sel=0;
        const t = text();
        if (dismissed === t) { menu = null; return; }
        dismissed = null;
        const before = chars.slice(0, cur).join('');
        if (historySearch) {
          const q = t.toLowerCase();
          const items = [...new Set([...o.history].reverse())].filter((h) => h.toLowerCase().includes(q))
            .slice(0, 50).map((h) => ({ label: h.replace(/\n/g, ' ⏎ '), value: h }));
          menu = { items, replace: chars.length, title: 'history (ctrl+r)', whole: true };
        } else {
          menu = o.complete?.({ before, text: t }) ?? null;
        }
        if (!menu?.items.length) menu = null;
        if (sel >= (menu?.items.length ?? 0)) sel = 0;
      };

      const accept = (submitIfAsked) => {
        const item = menu.items[sel];
        if (menu.whole) { setText(item.value); }
        else {
          chars.splice(cur - menu.replace, menu.replace, ...Array.from(item.value));
          cur = cur - menu.replace + Array.from(item.value).length;
        }
        historySearch = false;
        const submit = submitIfAsked && item.submit;
        menu = null;
        if (!submit) { updateMenu(); }
        return submit;
      };

      const render = (final = false, delta = 0) => {
        const prompt = o.prompt(text());
        const cont = ' '.repeat(Math.min(strWidth(prompt), 4));
        const lines = text().split('\n').map((l, i) => (i === 0 ? prompt : cont) + colorInput(l, i));
        const beforeLines = chars.slice(0, cur).join('').split('\n');
        const cursorLine = beforeLines.length - 1;
        const cursorCol = strWidth(cursorLine === 0 ? prompt : cont) + strWidth(beforeLines.at(-1));
        if (final) return this.draw(lines, lines.length - 1, null, true);
        const width = this.cols - 1;
        const extra = [];
        if (menu) {
          const count = Math.max(1,Math.min(MENU_ROWS,this.bodyRows-lines.length-3));
          const start = Math.max(0, Math.min(sel - Math.floor(count / 2), menu.items.length - count));
          const visible = menu.items.slice(start, start + count);
          const labelW = Math.min(Math.floor(width*0.55),28, Math.max(...visible.map((it) => strWidth(it.label))) + 2);
          visible.forEach((it, i) => {
            const active = start + i === sel;
            const label = it.desc ? padEnd(fitWidth(it.label,labelW), labelW) : it.label;
            const line = `${active ? cyan('❯ ') : '  '}${active ? cyan(label) : label}${it.desc ? gray(it.desc) : ''}`;
            extra.push(fitWidth(line, width));
          });
          const pos = menu.items.length > count ? ` ${sel + 1}/${menu.items.length}` : '';
          extra.push(gray(fitWidth(`  ↑↓ 선택 · tab 완성 · enter 선택 · esc 닫기${pos}${menu.title ? ` · ${menu.title}` : ''}`, width)));
        } else {
          for (const l of o.footer?.(text(), submitted()) ?? []) extra.push(fitWidth(l, width));
          if (chars.some((part) => part.source)) extra.push(gray(fitWidth('  Ctrl+O 원문 보기 · 블록 뒤에서 Backspace로 제거', width)));
        }
        // Keep long drafts scrollable without painting over terminal history.
        const available = Math.max(2,this.bodyRows-1);
        const reserve = Math.min(extra.length, available-1);
        const header=(o.header?.(width,text())??[]).slice(0,available-reserve-1);
        const height = available-reserve-header.length;
        const start = Math.max(0,Math.min(cursorLine-Math.floor(height/2),lines.length-height));
        const visible=[...header, ...lines.slice(start,start+height), ...extra.slice(0,reserve)];
        if(scroll && (delta||scroll.offset)){
          const used=visible.reduce((n,s)=>n+1+Math.floor(strWidth(s)/this.cols),0);
          if(scroll.move(delta,used)){this.rowsAbove=0;this.drawn=false;}
          if(scroll.offset && reserve)visible[visible.length-1]=scroll.hint();
        }
        this.draw(visible, header.length+cursorLine-start, cursorCol);
      };
      this.redraw = () => render();

      const finish = (value) => {
        this.handler = prevHandler;
        this.redraw = null;
        menu = null;
        if (value === undefined || value === null || o.transient?.(value)) this.clearRegion();
        else render(true);
        resolve(value);
      };

      this.handler = (s, key) => {
        const name = key.name;
        if(name==='wheel'){
          if(menu){sel=Math.min(menu.items.length-1,Math.max(0,sel-Math.sign(key.delta)));navigated=true;return render();}
          if(scroll)render(false,key.delta);
          return;
        }
        if(scroll?.offset){
          render(false,-Infinity);
          if(name==='end'||name==='escape')return;
        }
        if (name === 'paste') return insertPaste(s);
        if(o.shortcut && o.shortcut(key))return;
        if(name==='f1'&&o.onHome){o.onHome();return;}
        if(name==='pageup'&&o.onTranscript){o.onTranscript();return;}
        if (key.ctrl && name === 'o') {
          const block = chars.slice(0, cur).findLast((part) => part.source) ?? chars.find((part) => part.source);
          if (block) this.viewLines('붙여넣은 원문', block.source.split('\n'));
          else o.onLogs?.();
          return;
        }
        if (key.ctrl && name === 'g' && o.onAttachments) {
          const source = submitted(), handler = this.handler;
          o.onAttachments(source).then((range) => {
            if (this.handler !== handler) return;
            if (range && source === submitted()) removeMention(range);
            updateMenu();
            this.redraw = () => render();
            render();
          });
          return;
        }

        if (name === 'return' || name === 'enter') {
          if (key.meta || name === 'enter') { insert('\n'); updateMenu(); return render(); }
          if (menu) {
            // The token is already complete (e.g. "@file.png"): send instead of re-accepting.
            if (menu.path && !navigated && menu.replace) return finish(submitted());
            const typed = chars.slice(cur - menu.replace, cur).join('');
            if (!menu.whole && !menu.items[sel].needsArg && typed === menu.items[sel].value.trimEnd()) return finish(submitted());
            if (accept(true)) return finish(submitted());
            return render();
          }
          if (chars[cur - 1] === '\\') { chars.splice(cur - 1, 1, '\n'); return render(); }
          if (text() === '?') { setText(''); return render(); }
          return finish(submitted());
        }

        if (key.ctrl && name === 'c') {
          if (chars.length) { setText(''); historySearch = false; updateMenu(); return render(); }
          return finish(null);
        }
        if (key.ctrl && name === 'd') { if (!chars.length) return finish(undefined); }
        if (name === 'escape') {
          if (menu || historySearch) { dismissed = text(); historySearch = false; menu = null; return render(); }
          if (chars.length && Date.now() - escAt < 600) { setText(''); escAt = 0; updateMenu(); return render(); }
          escAt = Date.now();
          return;
        }
        if (key.shift && name === 'tab') { o.onShiftTab?.(); return render(); }
        if (name === 'tab') { if (menu) accept(false); return render(); }
        if (key.ctrl && name === 'r') { historySearch = true; sel = 0; updateMenu(); return render(); }
        if (key.ctrl && name === 'l') {
          this.clearRegion();
          scroll?.clear();
          this.out.write(this.out.statusRows ? '\x1b['+(this.out.statusRows+1)+';1H\x1b[J' : '\x1b[2J\x1b[H');
          return render();
        }

        if (name === 'up' || name === 'down') {
          if (menu) {
            navigated=true;
            const n = menu.items.length;
            sel = (sel + (name === 'up' ? n - 1 : 1)) % n;
            return render();
          }
          const start = lineStart(chars, cur), end = lineEnd(chars, cur);
          if ((name === 'up' && start > 0) || (name === 'down' && end < chars.length)) {
            const next = name === 'up' ? lineStart(chars, start - 1) : end + 1;
            cur = Math.min(next + cur - start, lineEnd(chars, next));
            return render();
          }
          if (!o.history.length) return;
          if (name === 'up') {
            if (histIdx === null) { draft = chars.slice(); histIdx = o.history.length; }
            if (histIdx > 0) histIdx--;
            setText(o.history[histIdx]);
          } else {
            if (histIdx === null) return;
            histIdx++;
            if (histIdx >= o.history.length) { histIdx = null; chars = draft; cur = chars.length; } else setText(o.history[histIdx]);
          }
          dismissed = text();
          menu = null;
          return render();
        }

        if (['left','right','home','end'].includes(name) || (key.ctrl && ['a','e'].includes(name))) menu=null;
        if (name === 'left') { cur = key.ctrl || key.meta ? wordLeft(chars, cur) : Math.max(0, cur - 1); return render(); }
        if (name === 'right') { cur = key.ctrl || key.meta ? wordRight(chars, cur) : Math.min(chars.length, cur + 1); return render(); }
        if (name === 'home' || (key.ctrl && name === 'a')) { cur = lineStart(chars, cur); return render(); }
        if (name === 'end' || (key.ctrl && name === 'e')) { cur = lineEnd(chars, cur); return render(); }

        let changed = false;
        if (name === 'backspace') {
          if (key.ctrl || key.meta) { const to = wordLeft(chars, cur); chars.splice(to, cur - to); cur = to; }
          else if (cur > 0) { chars.splice(cur - 1, 1); cur--; }
          changed = true;
        } else if (name === 'delete') {
          chars.splice(cur, 1); changed = true;
        } else if (key.ctrl && name === 'u') {
          const st = lineStart(chars, cur); chars.splice(st, cur - st); cur = st; changed = true;
        } else if (key.ctrl && name === 'k') {
          chars.splice(cur, lineEnd(chars, cur) - cur); changed = true;
        } else if (key.ctrl && name === 'w') {
          const to = wordLeft(chars, cur); chars.splice(to, cur - to); cur = to; changed = true;
        } else if (s && !key.ctrl && !key.meta && !/^[\x00-\x08\x0b-\x1f\x7f]$/.test(s) && !s.startsWith('\x1b')) {
          insert(s.replace(/\r\n?/g, '\n')); changed = true;
        }
        if (changed) {
          histIdx = null;
          updateMenu(); render();
        }
      };

      updateMenu();
      render();
    });
  }

  /** Paged, wrapped view. Returning restores the active prompt and cursor. */
  viewLines(title, lines, { diff = false, fromEnd = false, startLine=0 } = {}) {
    const previousHandler = this.handler, previousRedraw = this.redraw;
    this.clearRegion();
    return new Promise((resolve) => {
      let offset = fromEnd ? Infinity : 0, rows = [], page = 1, lastWidth = 0;
      const render = () => {
        const width = this.cols - 1;
        if (lastWidth !== width) {
          rows = [];
          let sourceRow=0;
          for (const line of lines) {
            if(!lastWidth && startLine>0 && sourceRow===startLine)offset=rows.length;
            sourceRow++;
            let row = '', used = 0;
            for (const ch of stripAnsi(line).replace(/\t/g, '    ').replace(/[\x00-\x1f\x7f]/g, '')) {
              const size = charWidth(ch.codePointAt(0));
              if (used + size > width) { rows.push(row); row = ''; used = 0; }
              row += ch; used += size;
            }
            rows.push(row);
          }
          lastWidth = width;
        }
        page = Math.max(1, this.bodyRows - 3);
        offset = Math.max(0, Math.min(offset, rows.length - page));
        this.draw([fitWidth(title, width), ...rows.slice(offset, offset + page).map(row => {
          if (!diff) return row;
          if (/^(diff --git |@@|--- |\+\+\+ )/.test(row)) return cyan(row);
          return row.startsWith('+') ? green(row) : row.startsWith('-') ? red(row) : row;
        }),
          gray(fitWidth(`${offset + 1}–${Math.min(rows.length, offset + page)}/${rows.length} · ↑↓ PgUp/PgDn · Esc 돌아가기`, width))]);
      };
      this.handler = (_, key) => {
        switch (key.name) {
          case 'wheel': offset-=key.delta; break;
          case 'up': offset--; break;
          case 'down': offset++; break;
          case 'pageup': offset -= page; break;
          case 'pagedown': offset += page; break;
          case 'home': offset = 0; break;
          case 'end': offset = rows.length; break;
          case 'n': case 'p': {
            if (!diff) return;
            const step = key.name==='n' ? 1 : -1;
            for (let i=offset+step; i>=0 && i<rows.length; i+=step) {
              if (rows[i].startsWith('@@')) { offset=i; break; }
            }
            break;
          }
          case 'escape': case 'return': case 'q':
            this.clearRegion();
            this.handler = previousHandler;
            this.redraw = previousRedraw;
            previousRedraw?.();
            resolve();
            return;
          default: return;
        }
        render();
      };
      this.redraw = render;
      render();
    });
  }

  /**
   * Arrow-key selection. Resolves with the chosen index, or -1 on Esc / Ctrl+C.
   * items: [{label, hint?}]
   */
  select(title, items, { initial = 0, detail = [], shortcuts = '',actionKeys=[] } = {}) {
    this.out.scrollback?.resume?.();
    const physical=detail.flatMap(line=>String(line).split(/\r\n?|\n/))
      .map(line=>line.replace(/\t/g,'    ').replace(/[\x00-\x08\x0b-\x1a\x1c-\x1f\x7f]/g,''));
    title=String(title).replace(/[\r\n\t]/g,' ');
    const prev = this.handler;
    return new Promise((resolve) => {
      let sel = initial;
      const render = () => {
        const w = this.cols - 1;
        const detailRows = Math.max(0,this.bodyRows-items.length-4);
        const lines = [fitWidth(title,w), ...physical.slice(0,detailRows).map(l=>fitWidth(l,w))];
        if (detailRows && detailRows < physical.length) lines[lines.length-1] = gray(shortcuts?'… d 전체 보기':'… 더 있음');
        const count = Math.max(1,this.bodyRows-lines.length-2);
        const start = Math.max(0,Math.min(sel-Math.floor(count/2),items.length-count));
        items.slice(start,start+count).forEach((it, index) => {
          const i = start+index;
          const label = (i+1)+'. '+(shortcuts[i]?shortcuts[i]+'  ':'')+String(it.label).replace(/[\r\n\t]/g,' ');
          const hint=String(it.hint??'').replace(/[\r\n\t]/g,' ');
          lines.push(fitWidth((i===sel?cyan('❯ '+label):'  '+label)+(hint?gray(' '+hint):''),w));
        });
        lines.push(gray(fitWidth(items.length>9 ? '  ↑↓ 이동 · Home/End · enter 선택 · esc 취소' :
          '  ↑↓ 이동 · enter 선택 · 숫자 바로 선택 · esc 취소', w)));
        this.draw(lines, lines.length - 1, 0);
      };
      this.redraw = render;
      const done = (i) => {
        this.clearRegion();
        this.handler = prev;
        this.redraw = null;
        resolve(i);
      };
      this.handler = (s, key) => {
        if (key.name === 'paste') return;
        if(!key.ctrl&&!key.meta&&actionKeys.includes(s?.toLowerCase()))return done({key:s.toLowerCase(),index:sel});
        if(key.name==='wheel'){
          if(!shortcuts){sel=Math.min(items.length-1,Math.max(0,sel-Math.sign(key.delta)));render();}
          return;
        }
        if(shortcuts && !key.ctrl && !key.meta && s?.length===1 && shortcuts.includes(s.toLowerCase()))
          return done(shortcuts.indexOf(s.toLowerCase()));
        if (key.name === 'home' || key.name === 'end') { sel = key.name==='home' ? 0 : items.length-1; return render(); }
        if (key.name === 'up') { sel = (sel + items.length - 1) % items.length; return render(); }
        if (key.name === 'down' || key.name === 'tab') { sel = (sel + 1) % items.length; return render(); }
        if (key.name === 'return') return done(sel);
        if (key.name === 'escape' || (key.ctrl && key.name === 'c')) return done(-1);
        const n = Number(s);
        if (items.length <= 9 && n >= 1 && n <= items.length) return done(n - 1);
      };
      render();
    });
  }

  /**
   * While the agent works: Esc / Ctrl+C call onAbort; other typing is kept for the next prompt.
   * Returns a function that stops watching.
   */
  watch(onAbort) {
    this.handler = (s, key) => {
      if (key.name === 'paste') { this.typeahead.push(...pasteParts(s)); return; }
      if (key.name === 'escape' || (key.ctrl && key.name === 'c')) return onAbort();
      if (key.name === 'backspace') { this.typeahead.pop(); return; }
      if (s && !key.ctrl && !key.meta && /^[^\x00-\x1f\x7f]+$/u.test(s)) this.typeahead.push(...Array.from(s));
    };
    return () => { this.handler = null; };
  }
}

function colorInput(line, i) {
  if (i !== 0) return line;
  if (line.startsWith('!')) return line;
  // Highlight a leading slash command and @mentions.
  return line
    .replace(/^(\/\S+)/, (m) => cyan(m))
    .replace(/(^|\s)(@\S+)/g, (m, sp, at) => sp + cyan(at));
}

const isWord = (c) => c !== undefined && /[\p{L}\p{N}_]/u.test(c);
function wordLeft(chars, cur) {
  let i = cur;
  while (i > 0 && !isWord(chars[i - 1])) i--;
  while (i > 0 && isWord(chars[i - 1])) i--;
  return i;
}
function wordRight(chars, cur) {
  let i = cur;
  while (i < chars.length && !isWord(chars[i])) i++;
  while (i < chars.length && isWord(chars[i])) i++;
  return i;
}
function lineStart(chars, cur) {
  let i = cur;
  while (i > 0 && chars[i - 1] !== '\n') i--;
  return i;
}
function lineEnd(chars, cur) {
  let i = cur;
  while (i < chars.length && chars[i] !== '\n') i++;
  return i;
}

export { stripAnsi };
